package consensus

import (
	"bytes"
	"sync"
	"testing"

	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// linkedGossip records every gossiped vertex so the driver can hand it to the
// peer half on its own schedule, modeling the mesh carrying a vertex across a
// healed partition without re-entering the producing DAG under its own lock.
// Gossip is now called outside roundMu (see Broadcaster's doc comment), so it
// can race with take() called from the driving test goroutine — both are
// guarded by mu.
type linkedGossip struct {
	mu  sync.Mutex
	out [][]byte // out holds the vertices gossiped since the last take
}

// Gossip records a copy of the gossiped vertex.
func (g *linkedGossip) Gossip(data []byte, fanout int) error {
	cp := make([]byte, len(data))
	copy(cp, data)

	g.mu.Lock()
	defer g.mu.Unlock()
	g.out = append(g.out, cp)
	return nil
}

// take returns the gossiped vertices and clears the buffer.
func (g *linkedGossip) take() [][]byte {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.out
	g.out = nil
	return out
}

// frozenVertex is a prebuilt vertex with its identity, ingested directly so the
// test controls exactly which frontier leaves each half holds.
type frozenVertex struct {
	data     []byte // data is the serialized vertex
	hash     Hash   // hash is the vertex hash
	round    uint64 // round is the vertex round
	producer Hash   // producer is the producing validator
}

// buildLinkedSpine builds a fully connected spine over rounds 0..maxRound: every
// validator produces one vertex per round citing every vertex of the previous
// round with proper producer links, so a cross-delivered leaf passes the receiving
// node's parent-quorum check. Vertices carry epoch 0. Returned in round-then-
// validator order, so round r's block starts at index r*len(vals).
func buildLinkedSpine(t *testing.T, vals []testValidator, maxRound uint64) []frozenVertex {
	t.Helper()

	var out []frozenVertex
	var prev []parentLink

	for r := uint64(0); r <= maxRound; r++ {
		var cur []parentLink
		for _, v := range vals {
			data := buildTestVertexWithParentLinks(t, v, r, 0, prev)
			vertex := types.GetRootAsVertex(data, 0)

			var h Hash
			copy(h[:], vertex.HashBytes())

			out = append(out, frozenVertex{data: data, hash: h, round: r, producer: v.pubKey})
			cur = append(cur, parentLink{hash: h, producer: v.pubKey})
		}
		prev = cur
	}

	return out
}

// newFrozenHalf builds the DAG of one node of a symmetrically frozen cluster. It
// holds the shared certified spine below the frontier round in full and only its
// own side's leaves at the frontier round, and is pinned at the frozen state
// (lastProducedRound = frontier, round = frontier+1). Its background loops are
// stopped so the test drives production tick by tick.
func newFrozenHalf(t *testing.T, vals []testValidator, vs *ValidatorSet, self testValidator, g Broadcaster, spine []frozenVertex, frontier uint64, ownLeaves []int) *DAG {
	t.Helper()

	dag := New(newTestStorage(t), vs, g, testSystemPod, 0, self.privKey, nil)
	dag.Close() // stop the background commit/liveness loops; the test drives production directly

	// Shared certified spine, rounds 0..frontier-1 in full.
	for i := 0; i < int(frontier)*len(vals); i++ {
		fv := spine[i]
		dag.store.add(fv.data, fv.hash, fv.round, fv.producer)
	}

	// Only this side's own leaves at the frozen frontier round.
	for _, i := range ownLeaves {
		fv := spine[i]
		dag.store.add(fv.data, fv.hash, fv.round, fv.producer)
	}

	dag.lastProducedRound.Store(frontier)
	dag.round.Store(frontier + 1)

	return dag
}

// TestSymmetricFreeze_RebroadcastReconverges pins the post-heal recovery of a
// symmetrically frozen cluster. Four equal-stake validators split 2|2: each side
// produced its own two frontier leaves but holds neither of the other side's, so
// each round frontier carries only two of four producers — below the three-of-four
// stake quorum — and neither side can produce the next round. Forward gossip fired
// once at production and never repeats, so once the sides reconnect the leaves the
// other needs are never re-announced. Re-broadcasting each side's own frozen leaf
// on the liveness tick is what carries the missing leaves across: once each side
// receives one leaf from the other it reaches quorum at the frontier round and
// produces frontier+1. Without the re-broadcast the cannot-produce branch is silent
// and both halves wedge forever (red).
func TestSymmetricFreeze_RebroadcastReconverges(t *testing.T) {
	const nvals = 4
	const frontier = 6

	vals, _ := newTestValidatorSet(nvals)
	spine := buildLinkedSpine(t, vals, frontier)

	base := int(frontier) * nvals
	gA := &linkedGossip{}
	gB := &linkedGossip{}

	_, vsA := reuseSet(vals)
	a := newFrozenHalf(t, vals, vsA, vals[0], gA, spine, frontier, []int{base + 0, base + 1})

	_, vsB := reuseSet(vals)
	b := newFrozenHalf(t, vals, vsB, vals[2], gB, spine, frontier, []int{base + 2, base + 3})

	converged := func(d *DAG) bool { return d.Round() >= frontier+2 }

	const maxTicks = 10
	for tick := 0; tick < maxTicks; tick++ {
		a.tryProduceVertex()
		b.tryProduceVertex()

		for _, data := range gA.take() {
			b.AddVertex(data)
		}
		for _, data := range gB.take() {
			a.AddVertex(data)
		}

		if converged(a) && converged(b) {
			break
		}
	}

	if !converged(a) || !converged(b) {
		t.Fatalf("frozen halves never reconverged: a.round=%d b.round=%d, want both >= %d", a.Round(), b.Round(), frontier+2)
	}
}

// newTickedNode opens a producing node whose loops are held back, so the test drives
// its liveness ticks one by one. It returns what the node gossips.
func newTickedNode(t *testing.T, db *storage.Storage, vals []testValidator, self testValidator) (*DAG, *linkedGossip) {
	t.Helper()

	g := &linkedGossip{}
	dag := New(db, stakedSet(keysOf(vals)), g, testSystemPod, 0, self.privKey, nil, WithDeferredStart())
	t.Cleanup(func() { dag.Close() })

	return dag, g
}

// TestFoundersStartedOneByOneLeaveRound0 starts each founder before the next one exists,
// so nobody receives a first vertex when it is produced. Only announcing it again can
// bring the network past round 0.
func TestFoundersStartedOneByOneLeaveRound0(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	nodes := make([]*DAG, len(vals))
	gossip := make([]*linkedGossip, len(vals))

	first := make([][]byte, len(vals))
	for i, v := range vals {
		nodes[i], gossip[i] = newTickedNode(t, newTestStorage(t), vals, v)
		nodes[i].tryProduceVertex()

		sent := gossip[i].take() // lost: no peer is there to receive it
		if len(sent) != 1 {
			t.Fatalf("founder %d produced %d vertices at its first tick, want 1", i, len(sent))
		}
		first[i] = sent[0]
	}

	for i, node := range nodes {
		node.tryProduceVertex()

		again := gossip[i].take()
		if len(again) != 1 || !bytes.Equal(again[0], first[i]) {
			t.Fatalf("founder %d announced %d vertices, want its first one again", i, len(again))
		}
	}

	for i, node := range nodes {
		for _, data := range first {
			node.AddVertex(data)
		}
		node.tryProduceVertex()
		if _, ok := node.store.getByRoundProducer(1, vals[i].pubKey); !ok {
			t.Errorf("founder %d is stuck at round 0", i)
		}
	}
}

// blockedFrontier stores a network stopped at a round only two of four founders reached:
// no quorum there, so nobody can produce the next one. The last founder never produced.
// It returns the vertices of the frontier.
func blockedFrontier(t *testing.T, db *storage.Storage, vals []testValidator, frontier uint64) []frozenVertex {
	t.Helper()

	spine := buildLinkedSpine(t, vals, frontier)
	last := spine[int(frontier)*len(vals):]
	st := newStore(db)

	for _, fv := range append(spine[:len(spine)-len(last):len(spine)-len(last)], last[:2]...) {
		if fv.producer != vals[len(vals)-1].pubKey {
			st.add(fv.data, fv.hash, fv.round, fv.producer)
		}
	}

	return last
}

// TestRebroadcastSurvivesARestart checks that a node blocked at its frontier announces
// its last vertex, restarted or not: its peers may still miss it.
func TestRebroadcastSurvivesARestart(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	const frontier = 3
	db := newTestStorage(t)
	want := blockedFrontier(t, db, vals, frontier)[0].data

	for name, lastProduced := range map[string]uint64{"running": frontier, "restarted": 0} {
		node, g := newTickedNode(t, db, vals, vals[0])
		node.round.Store(frontier + 1)
		node.lastProducedRound.Store(lastProduced)
		node.tryProduceVertex()

		if sent := g.take(); len(sent) != 1 || !bytes.Equal(sent[0], want) {
			t.Errorf("%s: %d vertices announced, want the last one of this node", name, len(sent))
		}
	}
}

// TestNothingProducedNothingAnnounced checks that a blocked node that never produced
// announces nothing, and above all no vertex of another producer.
func TestNothingProducedNothingAnnounced(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	const frontier = 3
	db := newTestStorage(t)
	blockedFrontier(t, db, vals, frontier)

	node, g := newTickedNode(t, db, vals, vals[3])
	node.round.Store(frontier + 1)
	node.tryProduceVertex()

	if sent := g.take(); len(sent) != 0 {
		t.Errorf("%d vertices announced, want none", len(sent))
	}
}
