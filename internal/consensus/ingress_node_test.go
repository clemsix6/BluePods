package consensus

import (
	"testing"

	"BluePods/internal/types"
)

// ingressNode is a node that only ingests, with no background loop: the test alone
// decides when a round is decided and when the buffer is retried, so whatever gets
// stored was stored by the delivery itself.
type ingressNode struct {
	*DAG
	decided map[uint64]anchorDecision // decided holds the verdict applied to each round the cursor passed
	asked   []Hash                    // asked are the hashes requested from peers since the last delivery
}

// FetchVertices records the requested hashes, as an asynchronous fetcher would.
func (n *ingressNode) FetchVertices(hashes []Hash) {
	n.asked = append(n.asked, hashes...)
}

// FetchRange ignores the request, so recovery rests on the requests by hash.
func (n *ingressNode) FetchRange(from, to uint64) {}

// newIngressNode builds a node over its own copy of the committee, each member with the
// same stake.
func newIngressNode(t *testing.T, committee []testValidator, opts ...Option) *ingressNode {
	t.Helper()

	_, vs := reuseSet(committee)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, committee[0].privKey, nil, append(opts, WithListenerMode())...)
	close(dag.stop)
	dag.wg.Wait()

	disableTxAuth(dag)
	setEqualStake(dag, committee, 25)

	node := &ingressNode{DAG: dag, decided: make(map[uint64]anchorDecision)}
	dag.vertexFetcher = node

	return node
}

// decide moves the commit cursor as far as it goes, recording each verdict it applies.
func (n *ingressNode) decide() {
	n.commitMu.Lock()
	defer n.commitMu.Unlock()

	for {
		round := n.lastCommitted
		status := n.anchorStatus(round)
		if !n.commitNextRound() {
			return
		}
		n.decided[round] = status
	}
}

// fetchFrom serves what the node asked for out of a peer's store, through the ingress
// path a fetch response takes.
func (n *ingressNode) fetchFrom(peer *ingressNode) {
	asked := n.asked
	n.asked = nil

	for _, hash := range asked {
		if data := peer.store.getRaw(hash); data != nil {
			n.AddVertex(data)
		}
	}
}

// recoverFrom alternates commit ticks and fetches from a peer.
func (n *ingressNode) recoverFrom(peer *ingressNode, ticks int) {
	for range ticks {
		n.decide()
		n.fetchFrom(peer)
	}
}

// storedFrom returns every vertex the node holds from the round up.
func (n *ingressNode) storedFrom(round uint64) map[Hash]bool {
	stored := make(map[Hash]bool)
	for r := round; r <= n.store.highestRound(); r++ {
		for _, hash := range n.store.getByRound(r) {
			stored[hash] = true
		}
	}

	return stored
}

// requireSameStored fails unless both nodes hold the same vertices from the round up.
func requireSameStored(t *testing.T, a, b *ingressNode, from uint64) {
	t.Helper()

	heldA, heldB := a.storedFrom(from), b.storedFrom(from)
	onlyA, onlyB := 0, 0
	for hash := range heldA {
		if !heldB[hash] {
			onlyA++
		}
	}
	for hash := range heldB {
		if !heldA[hash] {
			onlyB++
		}
	}

	if onlyA+onlyB > 0 {
		t.Errorf("stored sets differ from round %d: %d vertices only on the first node, %d only on the second", from, onlyA, onlyB)
	}
}

// requireSameDecisions fails unless both nodes decided every round of the span, each
// with the same kind and the same anchor, and committed at least one of them.
func requireSameDecisions(t *testing.T, a, b *ingressNode, from, to uint64) {
	t.Helper()

	commits := 0
	for r := from; r <= to; r++ {
		decA, okA := a.decided[r]
		decB, okB := b.decided[r]
		if !okA || !okB {
			t.Fatalf("round %d decided = %v and %v, cursors at %d and %d", r, okA, okB, a.lastCommitted, b.lastCommitted)
		}
		if decA != decB {
			t.Fatalf("round %d: one node decided %v, the other %v", r, decA, decB)
		}
		if decA.kind == anchorCommit {
			commits++
		}
	}

	if commits == 0 {
		t.Fatalf("no round from %d to %d was committed", from, to)
	}
}

// builtVertex is a signed vertex that can be delivered to several nodes.
type builtVertex struct {
	data     []byte // data is the serialized vertex
	hash     Hash   // hash is its identity
	producer Hash   // producer is the validator that signed it
}

// link returns the link an honest child names the vertex with.
func (b builtVertex) link() parentLink {
	return parentLink{hash: b.hash, producer: b.producer}
}

// buildVertexOver signs a vertex over the given parents.
func buildVertexOver(t *testing.T, v testValidator, round uint64, parents []parentLink) builtVertex {
	t.Helper()

	data := buildTestVertexWithParentLinks(t, v, round, 0, parents)

	return builtVertex{data: data, hash: vertexHashOf(data), producer: extractProducer(types.GetRootAsVertex(data, 0))}
}

// deliverTo hands a vertex to each node.
func (b builtVertex) deliverTo(nodes ...*ingressNode) {
	for _, node := range nodes {
		node.AddVertex(b.data)
	}
}
