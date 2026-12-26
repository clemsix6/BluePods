package consensus

import (
	"testing"

	"BluePods/internal/storage"
)

// eligibleEpochLen is the epoch length of the eligibility tests, long enough for a
// designation to reach every eligible member of a committee over one epoch.
const eligibleEpochLen = 400

// admitCommittedMember adds a validator to the live set with stake and records its
// registration as committed, as the production commit path does. It joins the
// committee at the next boundary.
func admitCommittedMember(dag *DAG, v testValidator, stake uint64) {
	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	dag.validators.AddWithStake(v.pubKey, "", [48]byte{}, stake, 0, false)
	dag.recordCommittedMember(v.pubKey)
}

// crossBoundary runs the transition that opens the given epoch.
func crossBoundary(dag *DAG, epoch uint64) {
	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	dag.transitionEpoch(epoch * eligibleEpochLen)
}

// designationsIn collects the producers designated over the rounds of an epoch.
func designationsIn(t *testing.T, dag *DAG, epoch uint64) map[Hash]bool {
	t.Helper()

	return designationsOver(t, dag, epoch*eligibleEpochLen+1, (epoch+1)*eligibleEpochLen)
}

// newLaggardDAG builds a DAG in epoch 1 whose committee is three producing founders and
// a laggard registered during epoch 0. The laggard produced its first committed vertex
// after the boundary, so only the next freeze may observe it.
func newLaggardDAG(t *testing.T, db *storage.Storage, vals []testValidator) (dag *DAG, laggard testValidator) {
	t.Helper()

	dag = New(db, stakedSet(keysOf(vals[:3])), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(eligibleEpochLen), WithDeferredStart())
	t.Cleanup(func() { dag.Close() })

	for _, v := range vals[:3] {
		markProduced(dag, v)
	}

	laggard = vals[3]
	admitCommittedMember(dag, laggard, testStake)
	crossBoundary(dag, 1)
	markProduced(dag, laggard)

	return dag, laggard
}

// assertSameDesignations checks that two nodes designate the same producer over the
// rounds of an epoch.
func assertSameDesignations(t *testing.T, a, b *DAG, epoch uint64) {
	t.Helper()

	for round := epoch*eligibleEpochLen + 1; round <= (epoch+1)*eligibleEpochLen; round++ {
		want, okA := a.anchorProducerFor(round)
		got, okB := b.anchorProducerFor(round)
		if !okA || !okB {
			t.Fatalf("round %d: designation missing (first=%v second=%v)", round, okA, okB)
		}
		if got != want {
			t.Fatalf("round %d: designation diverged: %x and %x", round, want[:4], got[:4])
		}
	}
}

// markProduced records a member's first committed vertex into the live produced set.
func markProduced(dag *DAG, v testValidator) {
	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	dag.recordProducedMember(v.pubKey)
}

// designationsOver collects the designated producer for every round in [from, to),
// failing when any round does not resolve.
func designationsOver(t *testing.T, dag *DAG, from, to uint64) map[Hash]bool {
	t.Helper()

	seen := make(map[Hash]bool)
	for round := from; round < to; round++ {
		producer, ok := dag.anchorProducerFor(round)
		if !ok {
			t.Fatalf("round %d: no anchor producer designated", round)
		}
		seen[producer] = true
	}

	return seen
}

// TestEligibilityExcludesFrozenMemberWithoutCommittedVertex is the wedge regression: a
// member whose registration is committed and frozen into a committee BEFORE it has any
// committed vertex is never designated; the rounds go to members with committed
// vertices. Its own first committed vertex does NOT make it designatable (eligibility
// changes only at freezes); the next freeze that observes its production does.
func TestEligibilityExcludesFrozenMemberWithoutCommittedVertex(t *testing.T) {
	vals, _ := newTestValidatorSet(5)
	dag, laggard := newLaggardDAG(t, newTestStorage(t), vals)

	holders, ok := dag.HoldersForEpoch(1)
	if !ok || holders.Len() != 4 {
		t.Fatalf("expected 4 frozen holders, got ok=%v len=%d", ok, holderLen(holders))
	}

	seen := designationsIn(t, dag, 1)
	if seen[laggard.pubKey] {
		t.Fatal("a member with no committed vertex at the freeze must not be designated")
	}
	if len(seen) != 3 {
		t.Fatalf("designation reached %d producer(s), want the 3 eligible ones", len(seen))
	}

	// The next freeze observes the laggard's production, not the fifth member's, which
	// has none.
	fifth := vals[4]
	admitCommittedMember(dag, fifth, testStake)
	crossBoundary(dag, 2)

	seen = designationsIn(t, dag, 2)
	if !seen[laggard.pubKey] {
		t.Fatal("the laggard must become designatable at the freeze that observes its production")
	}
	if seen[fifth.pubKey] {
		t.Fatal("the freshly frozen fifth member has no committed vertex and must not be designated")
	}
}

// TestEligibilityFullSnapshotFallback verifies the rule of epoch 0: while NO member
// of the snapshot has a committed vertex, designation rotates over the FULL
// snapshot; and an eligible set holding only non-members (all removed) also falls
// back to the full snapshot.
func TestEligibilityFullSnapshotFallback(t *testing.T) {
	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)
	t.Cleanup(func() { dag.Close() })

	seen := designationsOver(t, dag, 0, 200)
	if len(seen) < 2 {
		t.Fatalf("empty eligible set must fall back to the full snapshot, got %d producers", len(seen))
	}

	// Eligible set of only non-members: intersection with the holders is empty,
	// so the full snapshot stays designatable.
	stranger := newTestValidator()
	dag.commitMu.Lock()
	dag.eligibleHolders = map[Hash]bool{stranger.pubKey: true}
	dag.commitMu.Unlock()

	seen = designationsOver(t, dag, 0, 200)
	if len(seen) < 2 || seen[stranger.pubKey] {
		t.Fatalf("non-member eligible set must fall back to the full snapshot, got %d producers", len(seen))
	}
}

// TestEligibilityFreezesAtEpochBoundary is the removal-variant wedge regression: a
// member frozen into an epoch's holder snapshot with no committed vertex at that
// boundary is ineligible for the WHOLE epoch (its later production does not change
// the frozen set), and becomes designatable at the next boundary that observes it.
func TestEligibilityFreezesAtEpochBoundary(t *testing.T) {
	const epochLen = 50

	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(epochLen))
	t.Cleanup(func() { dag.Close() })

	// Two members have committed vertices before the first boundary.
	markProduced(dag, vals[0])
	markProduced(dag, vals[1])

	dag.commitMu.Lock()
	dag.transitionEpoch(epochLen)
	dag.commitMu.Unlock()

	// Every epoch-1 round designates one of the two producers frozen eligible at the
	// boundary; the two laggards are in the holder snapshot but never designated.
	for round := uint64(epochLen + 1); round <= 2*epochLen; round++ {
		producer, ok := dag.anchorProducerFor(round)
		if !ok {
			t.Fatalf("round %d: no designation", round)
		}
		if producer != vals[0].pubKey && producer != vals[1].pubKey {
			t.Fatalf("round %d designated a member with no committed vertex at the boundary: %x", round, producer[:4])
		}
	}

	// A laggard's first committed vertex mid-epoch changes nothing for this epoch.
	markProduced(dag, vals[2])
	for round := uint64(epochLen + 1); round <= 2*epochLen; round++ {
		if producer, _ := dag.anchorProducerFor(round); producer == vals[2].pubKey {
			t.Fatalf("round %d: mid-epoch production must not change the frozen eligible set", round)
		}
	}

	// The next boundary freeze observes it: epoch-2 rounds may designate it.
	dag.commitMu.Lock()
	dag.transitionEpoch(2 * epochLen)
	dag.commitMu.Unlock()

	seen := designationsOver(t, dag, 2*epochLen+1, 3*epochLen)
	if !seen[vals[2].pubKey] {
		t.Fatal("the member must become designatable at the boundary that observes its production")
	}
	if seen[vals[3].pubKey] {
		t.Fatal("a member still without committed vertices must stay ineligible")
	}
}

// TestEligibilityDeterministicAcrossViews verifies designation is a pure function of
// committed history: a node holding extra uncommitted vertices in its store designates
// exactly as one without them, next-epoch (forward-scan proxy) rounds included.
func TestEligibilityDeterministicAcrossViews(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	dagA, _ := newLaggardDAG(t, newTestStorage(t), vals)
	dagB, _ := newLaggardDAG(t, newTestStorage(t), vals)

	for r := uint64(0); r < 30; r++ {
		addDagVertex(t, dagA, vals[2], r, nil)
	}
	addDagVertex(t, dagB, vals[3], 40, nil)

	for epoch := uint64(0); epoch <= 2; epoch++ {
		assertSameDesignations(t, dagA, dagB, epoch)
	}
}

// TestEligibilitySurvivesRestart verifies the produced set and the frozen eligible
// sets are persisted atomically with the cursor and restored at boot: a restarted
// node designates identically, keeps the laggard excluded, and its next freeze still
// observes the pre-restart production.
func TestEligibilitySurvivesRestart(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	db := newTestStorage(t)
	before, laggard := newLaggardDAG(t, db, vals)

	// Persist exactly as the commit path does: cursor + epoch state in one batch.
	before.commitMu.Lock()
	before.store.saveCommitCursorBatch(eligibleEpochLen+1, before.epochStateKVs())
	before.commitMu.Unlock()

	after := New(db, stakedSet(keysOf(vals[:3])), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(eligibleEpochLen), WithDeferredStart(), WithSyncedValidators(before.validators.All()))
	t.Cleanup(func() { after.Close() })

	assertLaggardCarried(t, before, after, laggard)
}

// TestEligibilityCarriedInSyncBlob verifies a joiner installing the sync regime blob
// derives the identical eligibility: same designations, laggard excluded, and the
// produced set carried so later freezes on the joiner observe the same production.
func TestEligibilityCarriedInSyncBlob(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	src, laggard := newLaggardDAG(t, newTestStorage(t), vals)

	_, blob := src.ExportRegimeState()

	joiner := New(newTestStorage(t), stakedSet(keysOf(vals[:3])), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(eligibleEpochLen), WithDeferredStart(),
		WithSyncedRegimeState(blob), WithSyncedValidators(src.validators.All()))
	t.Cleanup(func() { joiner.Close() })

	assertLaggardCarried(t, src, joiner, laggard)
}

// assertLaggardCarried checks that a node resumed from another's epoch state designates
// as it does, never the laggard, and observes the laggard's production at its next
// freeze.
func assertLaggardCarried(t *testing.T, src, resumed *DAG, laggard testValidator) {
	t.Helper()

	assertSameDesignations(t, src, resumed, 0)
	assertSameDesignations(t, src, resumed, 1)
	if designationsIn(t, resumed, 1)[laggard.pubKey] {
		t.Fatal("the laggard is designated on the resumed node")
	}

	crossBoundary(resumed, 2)
	if !designationsIn(t, resumed, 2)[laggard.pubKey] {
		t.Fatal("the produced set was lost: the next freeze must observe the laggard")
	}
}

// TestEligibilityPersistsWithCursorWhenProducedChanges verifies a produced-set change
// off any regime event is persisted atomically with the cursor advance, so a restart
// between freezes never loses a member's first committed vertex.
func TestEligibilityPersistsWithCursorWhenProducedChanges(t *testing.T) {
	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)
	t.Cleanup(func() { dag.Close() })

	dag.commitMu.Lock()
	dag.regimeDirty = false // isolate: only the produced change should force the batch
	dag.recordProducedMember(vals[0].pubKey)
	if !dag.producedDirty {
		dag.commitMu.Unlock()
		t.Fatal("recording a first committed vertex must mark the produced set dirty")
	}
	dag.advanceCommitCursor(7) // non-boundary advance
	persisted := decodeMemberSet(dag.store.loadMetaBytes(producedMembersKey))
	dirtyAfter := dag.producedDirty
	dag.commitMu.Unlock()

	if dirtyAfter {
		t.Fatal("the cursor advance must clear the produced-dirty flag")
	}
	if !persisted[vals[0].pubKey] {
		t.Fatal("the produced set must be persisted with the cursor batch")
	}
}
