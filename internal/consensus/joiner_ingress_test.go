package consensus

import (
	"testing"

	"BluePods/internal/events"
)

// TestJoiners_OverlappingRegistrationsReachALaggingNode registers two validators a few
// rounds apart and has each produce as soon as a node that keeps up knows it. A second
// node receives the same vertices without deciding any round, so it knows neither. It
// must hold the same vertices all along, then decide the same rounds.
func TestJoiners_OverlappingRegistrationsReachALaggingNode(t *testing.T) {
	const last = 30
	founders, _ := newTestValidatorSet(4)
	joiners := []testValidator{newTestValidator(), newTestValidator()}
	ahead, lagging := newIngressNode(t, founders), newIngressNode(t, founders)
	registrations := map[uint64][]byte{
		3: buildValidRegisterATX(t, joiners[0].pubKey, testSystemPod, "quic://first:1"),
		4: buildValidRegisterATX(t, joiners[1].pubKey, testSystemPod, "quic://second:1"),
	}

	produced := 0
	for r := range uint64(last + 1) {
		var parents []Hash
		if r > 0 {
			parents = ahead.store.getByRound(r - 1)
		}

		var round [][]byte
		for i, v := range append(founders[:4:4], joiners...) {
			if !ahead.validators.Contains(v.pubKey) {
				continue
			}

			var txs [][]byte
			if atx := registrations[r]; atx != nil && i == 0 {
				txs = [][]byte{atx}
			}
			if i >= len(founders) {
				produced++
			}
			round = append(round, buildVertexAs(ahead, v, r, parents, txs))
		}

		for _, data := range round {
			ahead.AddVertex(data)
			lagging.AddVertex(data)
		}
		ahead.decide()
	}

	if produced < last/2 {
		t.Fatalf("setup: the joiners produced only %d vertices", produced)
	}

	// A vertex of the last round has no child to name it yet.
	for hash := range ahead.storedFrom(0) {
		if ahead.store.get(hash).Round() < last && !lagging.store.has(hash) {
			t.Fatalf("the lagging node lacks a vertex of round %d", ahead.store.get(hash).Round())
		}
	}

	lagging.decide()
	lagging.processPendingVertices()
	lagging.decide()

	requireSameDecisions(t, ahead, lagging, 0, last-3)
	requireSameStored(t, ahead, lagging, 0)
}

// buildVertexAs builds a vertex the way production does, signed by the validator and
// naming the real producers of its parents, which are read from the node's store.
func buildVertexAs(node *ingressNode, v testValidator, round uint64, parents []Hash, txs [][]byte) []byte {
	producer := &DAG{store: node.store, privKey: v.privKey, pubKey: v.pubKey, feeParams: node.feeParams, validators: node.validators}

	return producer.buildVertex(round, parents, txs)
}

const (
	// snapshotCut is the last round of the snapshot a joiner imports.
	snapshotCut = 40

	// snapshotFrom is the first round of its window.
	snapshotFrom = 20
)

// newSnapshotPair builds a node with the whole history of the first three validators,
// the fourth having gone silent before the window, and a joiner that imported the window.
func newSnapshotPair(t *testing.T, vals []testValidator) (full, joiner *ingressNode) {
	t.Helper()

	full = newIngressNode(t, vals)
	for r := range uint64(snapshotCut + 1) {
		producers := vals[:3]
		if r < snapshotFrom/2 {
			producers = vals
		}
		ingestRound(t, full.DAG, producers, r)
	}
	full.decide()

	joiner = newIngressNode(t, vals,
		WithLastCommittedRound(lastDecidedRound(full.lastCommitted)),
		WithImportData(full.ExportVertices(snapshotFrom, snapshotCut), nil))
	if !joiner.store.belowCommitFloor(snapshotFrom - 1) {
		t.Fatal("setup: the import set no floor under its window")
	}

	return full, joiner
}

// TestSnapshotJoiner_NeverStoresAChainOverAnInventedParent has one validator sign a
// vertex around the edge of a joiner's window, over a parent that does not exist, then a
// private chain up to the frontier. Nodes with the whole history can never store it, so a
// joiner that did would cite a vertex they can never hold.
func TestSnapshotJoiner_NeverStoresAChainOverAnInventedParent(t *testing.T) {
	for name, start := range map[string]uint64{
		"below the floor": snapshotFrom - 2,
		"at the floor":    snapshotFrom - 1,
		"above the floor": snapshotFrom,
	} {
		t.Run(name, func(t *testing.T) {
			vals, _ := newTestValidatorSet(4)
			full, joiner := newSnapshotPair(t, vals)

			chain := make(map[Hash]bool)
			parents := []parentLink{{hash: Hash{0xBA, 0x0D}, producer: Hash{0xBA, 0xD0}}}
			for r := start; r <= snapshotCut; r++ {
				b := buildVertexOver(t, vals[3], r, parents)
				b.deliverTo(full, joiner)
				chain[b.hash] = true
				parents = []parentLink{b.link()}
			}

			const last = snapshotCut + 20
			for r := uint64(snapshotCut + 1); r <= last; r++ {
				// The third validator is the joiner: it cites what the joiner holds.
				overFull, overJoiner := storedLinks(full.DAG, r-1), storedLinks(joiner.DAG, r-1)
				for i, v := range vals[:3] {
					cited := overFull
					if i == 2 {
						cited = overJoiner
					}
					buildVertexOver(t, v, r, cited).deliverTo(full, joiner)
				}
				full.recoverFrom(joiner, 1)
				joiner.recoverFrom(full, 1)
			}

			for hash := range chain {
				if joiner.store.has(hash) || full.store.has(hash) {
					t.Fatal("a vertex of the chain was stored")
				}
			}
			requireSameDecisions(t, full, joiner, joiner.lastCommitted-15, last-3)
			requireSameStored(t, full, joiner, snapshotFrom)
		})
	}
}

// TestSnapshotJoiner_OldVertexIsDroppedUntilNamed announces to a joiner the last vertex
// a validator signed before a long absence. Nobody names it, so the joiner keeps nothing
// of it and asks for nothing. Once a vertex names it, the same bytes are accepted.
func TestSnapshotJoiner_OldVertexIsDroppedUntilNamed(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	full, joiner := newSnapshotPair(t, vals)
	buf := captureEvents(t)

	old := buildVertexOver(t, vals[3], snapshotFrom-1, storedLinks(full.DAG, snapshotFrom-2))
	old.deliverTo(full, joiner)
	for range 3 {
		joiner.decide()
	}

	if load := joiner.pendingLoad(); load != (pendingLoad{}) {
		t.Errorf("the joiner kept %+v of a vertex nobody names", load)
	}
	if len(joiner.asked) != 0 {
		t.Errorf("the joiner asked for %d vertices", len(joiner.asked))
	}
	if recs := eventsNamed(t, buf, events.EvVertexRejected); len(recs) != 0 {
		t.Errorf("a vertex left aside was reported as rejected: %v", recs)
	}

	child := buildVertexOver(t, vals[0], snapshotFrom, append(storedLinks(full.DAG, snapshotFrom-1), old.link()))
	child.deliverTo(full, joiner)
	joiner.recoverFrom(full, snapshotCut)

	if !joiner.store.has(old.hash) || !joiner.store.has(child.hash) {
		t.Errorf("once named: old vertex stored = %v, child stored = %v", joiner.store.has(old.hash), joiner.store.has(child.hash))
	}
	requireSameStored(t, full, joiner, 0)
}

// TestNoSnapshot_OldVertexIsAlwaysSetAside delivers old vertices nobody names to a node
// that never imported a snapshot. It has no floor, so round zero included, it keeps them.
func TestNoSnapshot_OldVertexIsAlwaysSetAside(t *testing.T) {
	vals, dag := newPendingDAG(t)
	first := buildTestVertexWithParentLinks(t, newTestValidator(), 0, 0, nil)
	second := buildOrphan(t, vals[1], 1, vals[0])

	dag.AddVertex(first)
	dag.AddVertex(second)

	if held := pendingHashes(dag); !held[vertexHashOf(first)] || !held[vertexHashOf(second)] {
		t.Error("a node without a floor dropped an old vertex")
	}
}
