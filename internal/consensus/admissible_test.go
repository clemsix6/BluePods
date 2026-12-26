package consensus

import (
	"fmt"
	"testing"
)

// newAdmissDAG builds a DAG over the given committee with equal stakes and a
// frozen genesis snapshot.
func newAdmissDAG(t *testing.T, vals []testValidator, opts ...Option) *DAG {
	t.Helper()

	pubkeys := make([]Hash, len(vals))
	for i, v := range vals {
		pubkeys[i] = v.pubKey
	}

	dag := New(newTestStorage(t), NewValidatorSet(pubkeys), nil, testSystemPod, 0, vals[0].privKey, nil, opts...)
	t.Cleanup(func() { dag.Close() })
	setEqualStake(dag, vals, 25)

	return dag
}

// addLayer stores one vertex per producer at the round and returns their hashes.
func addLayer(t *testing.T, dag *DAG, producers []testValidator, round uint64, parents []Hash) []Hash {
	t.Helper()

	hashes := make([]Hash, len(producers))
	for i, v := range producers {
		hashes[i] = addDagVertex(t, dag, v, round, parents)
	}

	return hashes
}

// addTwin stores a second, distinct round vertex for the producer: the other half
// of an equivocation.
func addTwin(t *testing.T, dag *DAG, v testValidator, round uint64, parents []Hash) Hash {
	t.Helper()

	data := buildTestVertexAnchored(t, v, round, parents, 1, 1)
	hash := vertexHashOf(data)
	dag.store.add(data, hash, round, v.pubKey)

	return hash
}

// addLinkedVertex stores a vertex whose parent links carry the given producer
// fields, truthful or not.
func addLinkedVertex(t *testing.T, dag *DAG, v testValidator, round uint64, links []parentLink) Hash {
	t.Helper()

	data := buildTestVertexWithParentLinks(t, v, round, 0, links)
	hash := vertexHashOf(data)
	dag.store.add(data, hash, round, v.pubKey)

	return hash
}

// requireAdmissibility fails unless the predicate returns the wanted verdict.
func requireAdmissibility(t *testing.T, dag *DAG, hash Hash, want admissibility) {
	t.Helper()

	if got := dag.vertexAdmissibility(hash); got != want {
		t.Fatalf("admissibility: got %d, want %d", got, want)
	}
}

// TestAdmissibilityQuorumThreshold pins the threshold on committees of two sizes:
// a vertex citing only its producer's own previous one is thin, one producer short
// of the quorum is thin, exactly the quorum is admissible.
func TestAdmissibilityQuorumThreshold(t *testing.T) {
	for _, tc := range []struct{ size, quorum int }{{4, 3}, {7, 5}} {
		t.Run(fmt.Sprintf("%d validators", tc.size), func(t *testing.T) {
			vals, _ := newTestValidatorSet(tc.size)
			dag := newAdmissDAG(t, vals)
			layer := addLayer(t, dag, vals, 0, nil)

			own := addDagVertex(t, dag, vals[0], 1, layer[:1])
			short := addDagVertex(t, dag, vals[1], 1, layer[:tc.quorum-1])
			exact := addDagVertex(t, dag, vals[2], 1, layer[:tc.quorum])
			full := addDagVertex(t, dag, vals[3], 1, layer)

			requireAdmissibility(t, dag, own, thin)
			requireAdmissibility(t, dag, short, thin)
			requireAdmissibility(t, dag, exact, admissible)
			requireAdmissibility(t, dag, full, admissible)
		})
	}
}

// TestAdmissibilityWeighsStakeNotHeads verifies the quorum is one of capped stake:
// three producers of four stay thin when the stake they carry falls short.
func TestAdmissibilityWeighsStakeNotHeads(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	for i, stake := range []uint64{10, 10, 40, 40} {
		dag.validators.SetSelfStake(vals[i].pubKey, stake)
	}
	freezeGenesis(dag)

	layer := addLayer(t, dag, vals, 0, nil)
	light := addDagVertex(t, dag, vals[0], 1, layer[:3])
	heavy := addDagVertex(t, dag, vals[1], 1, layer[1:])

	requireAdmissibility(t, dag, light, thin)
	requireAdmissibility(t, dag, heavy, admissible)
}

// TestAdmissibilityOriginAndOrphans covers the ends of the DAG: an origin vertex
// needs no parent, a later one without any is thin, and a vertex this node does not
// hold has no verdict yet.
func TestAdmissibilityOriginAndOrphans(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)

	requireAdmissibility(t, dag, addDagVertex(t, dag, vals[0], 0, nil), admissible)
	requireAdmissibility(t, dag, addDagVertex(t, dag, vals[0], 1, nil), thin)
	requireAdmissibility(t, dag, Hash{0xAB}, notYetAdmissible)
}

// TestAdmissibilityMissingParentConverges verifies that a vertex with any absent
// parent has no verdict, whether the stored ones already carry the quorum or could
// not reach it, and that once the parent arrives the node answers as one that held
// everything from the start.
func TestAdmissibilityMissingParentConverges(t *testing.T) {
	vals, _ := newTestValidatorSet(4)

	for _, tc := range []struct {
		name    string        // name labels the case
		parents int           // parents is how many of the layer the child cites, the last one arriving late
		final   admissibility // final is the verdict of a node holding every parent
	}{
		{"quorum without the late parent", 4, admissible},
		{"quorum with the late parent", 3, admissible},
		{"thin even with the late parent", 2, thin},
	} {
		t.Run(tc.name, func(t *testing.T) {
			complete, late := newAdmissDAG(t, vals), newAdmissDAG(t, vals)
			layer := addLayer(t, complete, vals[:tc.parents], 0, nil)
			addLayer(t, late, vals[:tc.parents-1], 0, nil)

			child := addDagVertex(t, complete, vals[0], 1, layer)
			addDagVertex(t, late, vals[0], 1, layer)

			requireAdmissibility(t, complete, child, tc.final)
			requireAdmissibility(t, late, child, notYetAdmissible)

			addDagVertex(t, late, vals[tc.parents-1], 0, nil)
			requireAdmissibility(t, late, child, tc.final)
		})
	}
}

// TestAdmissibilityEquivocatorCountsOnce verifies that citing both halves of an
// equivocation adds the producer's stake a single time.
func TestAdmissibilityEquivocatorCountsOnce(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	layer := addLayer(t, dag, vals[:3], 0, nil)
	twin := addTwin(t, dag, vals[0], 0, nil)

	short := addDagVertex(t, dag, vals[1], 1, []Hash{layer[0], twin, layer[1]})
	quorum := addDagVertex(t, dag, vals[2], 1, []Hash{layer[0], twin, layer[1], layer[2]})

	requireAdmissibility(t, dag, short, thin)
	requireAdmissibility(t, dag, quorum, admissible)
}

// TestAdmissibilityIgnoresOtherRounds verifies that a parent outside the round just
// below weighs nothing, without spoiling a quorum that stands without it, and that
// its absence still leaves the vertex incomplete.
func TestAdmissibilityIgnoresOtherRounds(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	old := addLayer(t, dag, vals, 0, nil)
	layer := addLayer(t, dag, vals[:3], 1, old)
	sibling := addDagVertex(t, dag, vals[3], 2, layer)

	short := addDagVertex(t, dag, vals[0], 2, []Hash{layer[0], layer[1], old[2], old[3], sibling})
	quorum := addDagVertex(t, dag, vals[1], 2, append([]Hash{old[3]}, layer...))
	incomplete := addDagVertex(t, dag, vals[2], 2, append([]Hash{{0xCD}}, layer...))

	requireAdmissibility(t, dag, short, thin)
	requireAdmissibility(t, dag, quorum, admissible)
	requireAdmissibility(t, dag, incomplete, notYetAdmissible)
}

// TestAdmissibilityReadsProducerFromParent verifies that the producer field of a
// link has no say: naming another member gains no stake, and a wrong or empty name
// loses none.
func TestAdmissibilityReadsProducerFromParent(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	layer := addLayer(t, dag, vals[:3], 0, nil)
	twin := addTwin(t, dag, vals[0], 0, nil)

	lying := addLinkedVertex(t, dag, vals[1], 1, []parentLink{
		{hash: layer[0], producer: vals[0].pubKey},
		{hash: layer[1], producer: vals[1].pubKey},
		{hash: twin, producer: vals[2].pubKey},
	})
	misnamed := addLinkedVertex(t, dag, vals[2], 1, []parentLink{
		{hash: layer[0], producer: vals[0].pubKey},
		{hash: layer[1], producer: vals[0].pubKey},
		{hash: layer[2]},
	})

	requireAdmissibility(t, dag, lying, thin)
	requireAdmissibility(t, dag, misnamed, admissible)
}

// TestAdmissibilityOutsiderWeighsNothing verifies that a parent produced outside
// the snapshot is citable but carries no stake.
func TestAdmissibilityOutsiderWeighsNothing(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	layer := addLayer(t, dag, vals[:3], 0, nil)
	outside := addDagVertex(t, dag, newTestValidator(), 0, nil)

	requireAdmissibility(t, dag, addDagVertex(t, dag, vals[0], 1, []Hash{layer[0], layer[1], outside}), thin)
	requireAdmissibility(t, dag, addDagVertex(t, dag, vals[1], 1, append([]Hash{outside}, layer...)), admissible)
}

// TestAdmissibilityIsNotRecursive verifies that a thin parent still carries its
// producer's stake: the predicate reads a vertex's own parents and nothing deeper.
func TestAdmissibilityIsNotRecursive(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	origin := addDagVertex(t, dag, vals[0], 0, nil)
	thinLayer := addLayer(t, dag, vals[:3], 1, []Hash{origin})

	requireAdmissibility(t, dag, thinLayer[0], thin)
	requireAdmissibility(t, dag, addDagVertex(t, dag, vals[0], 2, thinLayer), admissible)
}

// TestAdmissibilityWeighsUnderParentRound verifies that across an epoch boundary
// the parents are weighed by the committee of their own round, not the child's.
func TestAdmissibilityWeighsUnderParentRound(t *testing.T) {
	const epochLength = 4

	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals, WithEpochLength(epochLength))
	dag.setCurrentEpoch(1)
	dag.prevEpochHolders = snapshotOf(dag.validators)
	dag.epochHolders = NewValidatorSet(nil)
	dag.epochHolders.AddWithStake(vals[3].pubKey, "", [48]byte{}, 25, 0, false)
	dag.publishEpochMirror()

	tail := addLayer(t, dag, vals[:3], epochLength, nil)
	crossing := addLayer(t, dag, vals[:3], epochLength+1, tail)
	inside := addDagVertex(t, dag, vals[0], epochLength+2, crossing)

	requireAdmissibility(t, dag, crossing[0], admissible)
	requireAdmissibility(t, dag, inside, thin)
}

// TestAdmissibilityDecisionPass verifies that a pass answers one vertex the same way
// throughout, that all three verdicts reach its caller, and that a later pass starts
// from the weights and the parents it finds.
func TestAdmissibilityDecisionPass(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dag := newAdmissDAG(t, vals)
	layer := addLayer(t, dag, vals[:3], 0, nil)
	quorum := addDagVertex(t, dag, vals[0], 1, layer)
	short := addDagVertex(t, dag, vals[1], 1, layer[:2])

	frozen := dag.epochHolders
	dag.epochHolders = nil
	dag.publishEpochMirror()

	unresolved := newDecisionPass(dag)
	requirePassStatus(t, unresolved, quorum, notYetAdmissible)
	requirePassStatus(t, unresolved, short, notYetAdmissible)

	dag.epochHolders = frozen
	dag.publishEpochMirror()

	requirePassStatus(t, unresolved, quorum, notYetAdmissible)

	resolved := newDecisionPass(dag)
	requirePassStatus(t, resolved, quorum, admissible)
	requirePassStatus(t, resolved, short, thin)
}

// requirePassStatus fails unless the pass returns the wanted verdict.
func requirePassStatus(t *testing.T, p *decisionPass, hash Hash, want admissibility) {
	t.Helper()

	if got := p.status(hash); got != want {
		t.Fatalf("pass status: got %d, want %d", got, want)
	}
}
