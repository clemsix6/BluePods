package consensus

import (
	"fmt"
	"testing"
)

// pendingPeer is a mesh peer that serves the vertices it holds by hash, through the
// ingress path a fetch response takes. It serves no range, so a test that completes
// shows what the requests by hash achieve alone.
type pendingPeer struct {
	held  map[Hash][]byte // held maps each vertex the peer holds to its bytes
	asked []Hash          // asked are the hashes requested since the last delivery
}

// FetchVertices records the requested hashes, as an asynchronous fetcher would.
func (p *pendingPeer) FetchVertices(hashes []Hash) {
	p.asked = append(p.asked, hashes...)
}

// FetchRange ignores the request.
func (p *pendingPeer) FetchRange(from, to uint64) {}

// hold adds a vertex to what the peer can serve and returns a link to it.
func (p *pendingPeer) hold(data []byte, v testValidator) parentLink {
	hash := vertexHashOf(data)
	p.held[hash] = data

	return parentLink{hash: hash, producer: v.pubKey}
}

// stallTicks runs the wait-stall recovery at the round, delivering after each tick what
// the peer holds of the hashes the node asked for.
func (p *pendingPeer) stallTicks(dag *DAG, round uint64, ticks int) {
	for range ticks {
		dag.commitMu.Lock()
		dag.onWaitStall(round)
		dag.commitMu.Unlock()

		asked := p.asked
		p.asked = nil

		for _, hash := range asked {
			if data, ok := p.held[hash]; ok {
				dag.AddVertex(data)
			}
		}
	}
}

// newPendingPeer wires an empty peer to the node.
func newPendingPeer(dag *DAG) *pendingPeer {
	peer := &pendingPeer{held: make(map[Hash][]byte)}
	dag.vertexFetcher = peer

	return peer
}

// fillShare delivers enough waiting vertices of the producer, all at one round, to fill
// a share. Their parents exist nowhere, so they wait for good.
func fillShare(t *testing.T, dag *DAG, v testValidator, round uint64) {
	t.Helper()

	for i := range maxPendingShareEntries {
		absent := parentLink{hash: Hash{0xEE, byte(i), byte(i >> 8)}, producer: v.pubKey}
		dag.AddVertex(buildTestVertexWithParentLinks(t, v, round, 0, []parentLink{absent}))
	}
}

// TestPendingHistory_OwnNoiseNeverDropsWhatOthersName has a committee member fill its
// own share with low rounds, then sign a genuine vertex that waits for a parent it kept
// from this node. An honest chain is built on that vertex, so the node has to end up
// storing it: the noise may cost its signer's share, never the honest one's.
func TestPendingHistory_OwnNoiseNeverDropsWhatOthersName(t *testing.T) {
	vals, dag := newPendingDAG(t)
	peer := newPendingPeer(dag)
	malicious, honest := vals[3], vals[1]

	ingestRound(t, dag, vals[:3], 0)
	ingestRound(t, dag, vals[:3], 1)

	withheld := peer.hold(buildTestVertexWithParentLinks(t, malicious, 0, 0, nil), malicious)
	parent := peer.hold(buildTestVertexWithParentLinks(t, malicious, 1, 0, append(storedLinks(dag, 0), withheld)), malicious)
	genuine := peer.hold(buildTestVertexWithParentLinks(t, malicious, 2, 0, append(storedLinks(dag, 1), parent)), malicious)

	fillShare(t, dag, malicious, 1)

	tip := genuine
	for round := uint64(3); round < 20; round++ {
		tip = peer.hold(buildTestVertexWithParentLinks(t, honest, round, 0, []parentLink{tip}), honest)
		dag.AddVertex(peer.held[tip.hash])
	}

	peer.stallTicks(dag, 2, 10)

	if !dag.store.has(genuine.hash) {
		t.Error("the genuine vertex was never stored although an honest vertex names it")
	}
	if !dag.store.has(tip.hash) {
		t.Error("the honest chain above it was never stored")
	}
}

// serveHistory has an honest vertex name the tips at the round above theirs, delivers it
// alone, and lets the node recover the rest from the peer. It fails unless everything the
// peer holds ends up stored.
func serveHistory(t *testing.T, dag *DAG, peer *pendingPeer, honest testValidator, round uint64, tips []parentLink, ticks int) {
	t.Helper()

	dag.AddVertex(buildTestVertexWithParentLinks(t, honest, round, 0, tips))

	missing := len(peer.held)
	for tick := 0; missing > 0 && tick < ticks; tick++ {
		peer.stallTicks(dag, 1, 1)

		missing = 0
		for hash := range peer.held {
			if !dag.store.has(hash) {
				missing++
			}
		}
	}

	if missing > 0 {
		t.Fatalf("%d of %d vertices were never stored", missing, len(peer.held))
	}
}

// pendingHashes returns what the buffer holds as it stands, no share applied.
func pendingHashes(dag *DAG) map[Hash]bool {
	dag.pendingMu.Lock()
	defer dag.pendingMu.Unlock()

	hashes := make(map[Hash]bool)
	for hash := range dag.pendingVertices {
		hashes[hash] = true
	}

	return hashes
}

// TestPendingHistory_ChainLongerThanAShareCompletes hides a chain deeper than a share
// behind one honest vertex. The top of the chain has to give way for its bottom to be
// reached, then come back.
func TestPendingHistory_ChainLongerThanAShareCompletes(t *testing.T) {
	vals, dag := newPendingDAG(t)
	peer := newPendingPeer(dag)

	const depth = maxPendingShareEntries + 100
	var parents []parentLink
	for round := range uint64(depth) {
		parents = []parentLink{peer.hold(buildTestVertexWithParentLinks(t, vals[3], round, 0, parents), vals[3])}
	}

	serveHistory(t, dag, peer, vals[1], depth, parents, 4*depth)
}

// TestPendingHistory_RoundWiderThanAShareCompletes hides a round with more vertices than
// a share holds behind one honest vertex, over a root the node lacks as well.
func TestPendingHistory_RoundWiderThanAShareCompletes(t *testing.T) {
	vals, dag := newPendingDAG(t)
	peer := newPendingPeer(dag)

	root := peer.hold(buildTestVertexWithParentLinks(t, vals[3], 0, 0, nil), vals[3])
	withheld := peer.hold(buildTestVertexWithParentLinks(t, vals[2], 0, 0, nil), vals[2])

	// Each vertex of the round differs from the others by an equivocation of the root.
	signer := newSigner(t, vals[3])
	var wide []parentLink
	for i := range maxPendingShareEntries + 100 {
		other := peer.hold(signer.signVertexWith(0, nil, buildTestATX(t, fmt.Sprintf("root_%d", i), nil, nil, 0)).data, vals[3])
		wide = append(wide, peer.hold(buildTestVertexWithParentLinks(t, vals[3], 1, 0, []parentLink{root, withheld, other}), vals[3]))
	}

	serveHistory(t, dag, peer, vals[1], 2, wide, maxPendingShareEntries)
}
