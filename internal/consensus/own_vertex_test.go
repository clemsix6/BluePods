package consensus

import (
	"strings"
	"testing"

	"BluePods/internal/types"
)

// produce makes the node attempt one vertex, and returns what it would send. The node
// signs nothing otherwise, or each vertex delivered to it would trigger an attempt.
func (n *ingressNode) produce() [][]byte {
	n.listenerMode = false
	defer func() { n.listenerMode = true }()

	return n.produceVertex()
}

// TestProduction_NeverSignsOverNoParent starts a joiner whose snapshot vouches for none of
// the producers of the round below. It must wait: every peer refuses a vertex without
// parents for good, and then everything its producer builds on it.
func TestProduction_NeverSignsOverNoParent(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	joiner := newIngressNode(t, vals, WithMinValidators(4))
	peer := newIngressNode(t, vals, WithMinValidators(4))
	joiner.enterTransition(0)
	peer.enterTransition(0)
	joiner.syncModeActive = true
	joiner.trustedProducers = map[Hash]bool{vals[2].pubKey: true}
	joiner.round.Store(1)
	joiner.pendingTxs = [][]byte{buildTestATX(t, "kept", nil, nil, 0)}

	buildVertexOver(t, vals[1], 0, nil).deliverTo(joiner, peer)
	if sent := joiner.produce(); len(sent) != 0 {
		t.Errorf("the joiner sent %d vertices over no trusted parent", len(sent))
	}
	if len(joiner.pendingTxs) != 1 {
		t.Errorf("%d transactions wait, want the one submitted", len(joiner.pendingTxs))
	}

	buildVertexOver(t, vals[2], 0, nil).deliverTo(joiner, peer)
	sent := joiner.produce()
	if len(sent) != 1 {
		t.Fatalf("the joiner sent %d vertices over a trusted parent, want 1", len(sent))
	}
	if peer.AddVertex(sent[0]); !peer.store.has(vertexHashOf(sent[0])) {
		t.Error("a peer refused the joiner's first vertex")
	}
}

// TestProduction_FillsVerticesWithinTheLimit queues more transactions than one vertex may
// carry, one of which could never fit. Each vertex must be one a peer stores, and every
// other transaction must travel once, in order.
func TestProduction_FillsVerticesWithinTheLimit(t *testing.T) {
	const count = 10

	vals, _ := newTestValidatorSet(4)
	node, peer := newIngressNode(t, vals), newIngressNode(t, vals)

	var want []string
	for i := range count {
		name := string(rune('a' + i))
		want = append(want, name)
		node.pendingTxs = append(node.pendingTxs, buildTestATX(t, strings.Repeat(name, maxVertexBytes/4), nil, nil, 0))
	}
	impossible := buildTestATX(t, strings.Repeat("Z", maxVertexBytes), nil, nil, 0)
	node.pendingTxs = append([][]byte{impossible}, node.pendingTxs...)

	var got []string
	for round := uint64(0); round < count && len(got) < count; round++ {
		sent := node.produce()
		if len(sent) != 1 {
			t.Fatalf("round %d: %d vertices sent, want 1", round, len(sent))
		}
		peer.AddVertex(sent[0])
		if !peer.store.has(vertexHashOf(sent[0])) {
			t.Fatalf("round %d: a peer refused a vertex of %d bytes", round, len(sent[0]))
		}
		got = append(got, carriedNames(sent[0])...)

		var parents []parentLink
		if round > 0 {
			parents = storedLinks(peer.DAG, round-1)
		}
		for _, v := range vals[1:] {
			buildVertexOver(t, v, round, parents).deliverTo(node, peer)
		}
	}

	if strings.Join(got, "") != strings.Join(want, "") {
		t.Errorf("carried %q, want %q", got, want)
	}
}

// carriedNames returns the first letter of the function each transaction of a vertex calls.
func carriedNames(data []byte) []string {
	vertex := types.GetRootAsVertex(data, 0)

	var names []string
	var atx types.AttestedTransaction
	for i := range vertex.TransactionsLength() {
		vertex.Transactions(&atx, i)
		names = append(names, string(atx.Transaction(nil).FunctionName()[:1]))
	}

	return names
}
