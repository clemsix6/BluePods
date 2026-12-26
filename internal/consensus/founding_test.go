package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/index"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// foundingEpochLen is the epoch length of the founding tests.
const foundingEpochLen = 10

// committeeOf returns the canonical bytes of an epoch's frozen committee, stakes, keys
// and addresses included.
func committeeOf(t *testing.T, dag *DAG, epoch uint64) []byte {
	t.Helper()

	holders, ok := dag.HoldersForEpoch(epoch)
	if !ok {
		t.Fatalf("epoch %d has no committee", epoch)
	}

	return encodeHolderSnapshot(holders)
}

// openFounded opens a DAG over a storage with the given founders, its loops held back.
func openFounded(t *testing.T, db *storage.Storage, founders *ValidatorSet, opts ...Option) *DAG {
	t.Helper()

	opts = append(opts, WithEpochLength(foundingEpochLen), WithDeferredStart())

	dag := New(db, newLiveSet(founders.All()), nil, testSystemPod, 0, newTestValidator().privKey, nil, opts...)
	t.Cleanup(func() { dag.Close() })
	disableTxAuth(dag)

	params := DefaultFeeParams()
	dag.SetFeeSystem(newMockCoinStore(), &params, nil)

	return dag
}

// register commits a validator's registration through the handler of the commit path.
func register(t *testing.T, dag *DAG, v testValidator) {
	t.Helper()

	atx := types.GetRootAsAttestedTransaction(buildValidRegisterATX(t, v.pubKey, testSystemPod, "192.0.2.1:9000"), 0)

	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	if reason := dag.handleRegisterValidator(atx.Transaction(nil)); reason != "" {
		t.Fatalf("registration refused: %s", reason)
	}
}

// bondAndDelegate commits a bond of the sender on itself and a delegation to another
// validator, both paid from one funded coin.
func bondAndDelegate(t *testing.T, dag *DAG, sender, target Hash) {
	t.Helper()

	coin := Hash{0xC0}
	dag.coinStore.SetObject(buildTestCoinObject(coin, 1000, sender, 0))

	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	if !dag.handleBond(buildStakeTx(t, sender, coin, "bond", 300)) {
		t.Fatal("bond refused")
	}
	if !dag.handleDelegate(buildDelegateTx(t, sender, coin, target, "delegate", 200, true)) {
		t.Fatal("delegation refused")
	}
}

// persistAt writes a DAG's epoch state with a commit cursor, as a committed round does.
func persistAt(dag *DAG, cursor uint64) {
	dag.commitMu.Lock()
	defer dag.commitMu.Unlock()

	dag.store.saveCommitCursorBatch(cursor, append(dag.epochStateKVs(), dag.liveValidatorsKV()))
}

// TestFoundersStayTheCommitteeOfEpoch0 checks that nothing committed in epoch 0 reaches
// its committee, neither while it runs nor after a restart in it or in the next one, and
// that a registrant enters at the first boundary.
func TestFoundersStayTheCommitteeOfEpoch0(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	registrant := newTestValidator()
	db := newTestStorage(t)

	dag := openFounded(t, db, founders)
	want := committeeOf(t, dag, 0)

	register(t, dag, registrant)
	bondAndDelegate(t, dag, registrant.pubKey, vals[0].pubKey)
	bondAndDelegate(t, dag, vals[1].pubKey, registrant.pubKey)

	if dag.validators.Get(registrant.pubKey).SelfStake == 0 {
		t.Fatal("fixture: the registrant holds no live stake")
	}
	if !bytes.Equal(committeeOf(t, dag, 0), want) {
		t.Fatal("the committee of epoch 0 moved while it ran")
	}

	persistAt(dag, 3)
	dag = openFounded(t, db, founders)
	if !bytes.Equal(committeeOf(t, dag, 0), want) {
		t.Fatal("a restart in epoch 0 changed its committee")
	}
	if live := dag.validators.Get(registrant.pubKey); live == nil || live.SelfStake == 0 {
		t.Fatal("a restart in epoch 0 lost the registrant or its stake")
	}

	dag.commitMu.Lock()
	dag.transitionEpoch(foundingEpochLen)
	dag.commitMu.Unlock()
	assertRegistrantEntered(t, dag, registrant, want)

	persistAt(dag, foundingEpochLen+1)
	assertRegistrantEntered(t, openFounded(t, db, founders), registrant, want)
}

// assertRegistrantEntered checks a node in epoch 1: the registrant sits in its committee
// and not in the one of epoch 0, which every founder still anchors.
func assertRegistrantEntered(t *testing.T, dag *DAG, registrant testValidator, epoch0 []byte) {
	t.Helper()

	if dag.Epoch() != 1 {
		t.Fatalf("node is in epoch %d, want 1", dag.Epoch())
	}
	if !bytes.Equal(committeeOf(t, dag, 0), epoch0) {
		t.Fatal("epoch 0 has another committee once it is over")
	}

	holders, _ := dag.HoldersForEpoch(1)
	if !holders.Contains(registrant.pubKey) {
		t.Fatal("the registrant did not enter at the first boundary")
	}
}

// TestFoundersAreCopied checks that the committee shares nothing with the live set, which
// is the very set given to New on a fresh chain.
func TestFoundersAreCopied(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	dag := New(newTestStorage(t), founders, nil, testSystemPod, 0, vals[0].privKey, nil, WithDeferredStart())
	t.Cleanup(func() { dag.Close() })
	want := committeeOf(t, dag, 0)

	dag.validators.SetSelfStake(vals[0].pubKey, 9999)
	dag.validators.Remove(vals[1].pubKey)

	if !bytes.Equal(committeeOf(t, dag, 0), want) {
		t.Fatal("the committee of epoch 0 follows the live set")
	}
}

// TestDesignationOfEpoch0OutlivesItsBoundary checks that a late node in epoch 1 anchors
// the last rounds of epoch 0 as the node that decided them did: a founder silent in
// epoch 0 stays designated there.
func TestDesignationOfEpoch0OutlivesItsBoundary(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	dag := openFounded(t, newTestStorage(t), founders)
	markProduced(dag, vals[0])

	before := make([]Hash, foundingEpochLen)
	for round := range before {
		before[round], _ = dag.anchorProducerFor(uint64(round))
	}

	dag.commitMu.Lock()
	dag.transitionEpoch(foundingEpochLen)
	dag.commitMu.Unlock()

	for round, want := range before {
		if got, ok := dag.anchorProducerFor(uint64(round)); !ok || got != want {
			t.Fatalf("round %d designates %x after the boundary, %x before", round, got[:4], want[:4])
		}
	}
}

// TestSnapshotCannotGiveTheEpoch0Committee joins on snapshots that claim another
// committee for epoch 0, as the current epoch and as the previous one. The claim is
// ignored with everything that goes with it.
func TestSnapshotCannotGiveTheEpoch0Committee(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	_, claimed := newTestValidatorSet(3)
	members := memberSetOf(vals[:1]) // would leave a single founder to anchor every round

	for epoch := uint64(0); epoch <= 1; epoch++ {
		liar := &DAG{
			epochHolders: claimed, prevEpochHolders: claimed, nextEpochHolders: claimed,
			eligibleHolders: members, prevEligibleHolders: members, nextEligibleHolders: members,
		}
		liar.setCurrentEpoch(epoch)

		joiner := openFounded(t, newTestStorage(t), founders,
			WithSyncedRegimeState(liar.encodeRegimeState()), WithLastCommittedRound(epoch*foundingEpochLen+3))
		if joiner.Epoch() != epoch {
			t.Fatalf("snapshot of epoch %d not adopted", epoch)
		}

		honest := openFounded(t, newTestStorage(t), founders)
		if !bytes.Equal(committeeOf(t, joiner, 0), committeeOf(t, honest, 0)) {
			t.Fatalf("a snapshot of epoch %d gave epoch 0 another committee", epoch)
		}

		// From epoch 0, the rounds past its end are read ahead with the same founders.
		last := uint64(foundingEpochLen)
		if epoch == 0 {
			last = 2 * foundingEpochLen
		}
		for round := uint64(1); round < last; round++ {
			got, _ := joiner.anchorProducerFor(round)
			if want, _ := honest.anchorProducerFor(round); got != want {
				t.Fatalf("snapshot of epoch %d: round %d designates %x, want %x", epoch, round, got[:4], want[:4])
			}
		}
	}
}

// TestDiskCannotGiveTheEpoch0Committee restarts on a storage whose epoch 0 committee is
// not the founders'.
func TestDiskCannotGiveTheEpoch0Committee(t *testing.T) {
	_, founders := newTestValidatorSet(4)
	_, others := newTestValidatorSet(3)
	db := newTestStorage(t)

	persistAt(openFounded(t, db, others), 3)

	restarted := openFounded(t, db, founders)
	if !bytes.Equal(committeeOf(t, restarted, 0), encodeHolderSnapshot(founders)) {
		t.Fatal("the disk gave epoch 0 another committee than the founders")
	}
}

// TestRegistrationRoundDoesNotSplitEpoch0 feeds two nodes the same vertices and the same
// registrations, committed at different points of epoch 0. A node that catches up sees
// them that way. Both must hold one committee and anchor one index root.
func TestRegistrationRoundDoesNotSplitEpoch0(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	first, second := newTestValidator(), newTestValidator()
	spine := buildTaggedSpine(t, vals, 6)

	run := func(early bool) (*DAG, *index.Manager) {
		idx := index.NewManager()
		dag := openFounded(t, newTestStorage(t), founders, WithIndexer(idx), WithDomainStore(newMockDomainStore()))
		if early {
			register(t, dag, first)
			register(t, dag, second)
		}
		ingest(dag, spine, forwardOrder(len(spine)))
		dag.checkCommits()
		if !early {
			register(t, dag, second)
			register(t, dag, first)
		}

		return dag, idx
	}

	early, earlyIndex := run(true)
	late, lateIndex := run(false)

	if early.LastCommittedRound() == 0 || early.LastCommittedRound() != late.LastCommittedRound() {
		t.Fatalf("cursors %d and %d, want one past round 0", early.LastCommittedRound(), late.LastCommittedRound())
	}
	if !bytes.Equal(committeeOf(t, early, 0), committeeOf(t, late, 0)) {
		t.Fatal("the round of a registration split the committee of epoch 0")
	}

	earlyRound, earlyRoot := earlyIndex.CommittedFrontier()
	lateRound, lateRoot := lateIndex.CommittedFrontier()
	if earlyRound == 0 || earlyRound != lateRound || earlyRoot != lateRoot {
		t.Fatalf("anchors differ: round %d root %x, round %d root %x", earlyRound, earlyRoot, lateRound, lateRoot)
	}
	if earlyIndex.Root() != lateIndex.Root() {
		t.Fatal("the index roots differ once both nodes applied the same registrations")
	}
}

// TestLiveSetAuthority opens a node over each source of a live set. The snapshot's set
// wins over the disk's, and the founders are only the start of a chain nothing was
// persisted for: a persisted set left empty stays empty.
func TestLiveSetAuthority(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	founders.SetRewardCoin(vals[0].pubKey, Hash{0xC0})
	setOf := func(key byte) *ValidatorSet {
		set := NewValidatorSet(nil)
		set.AddWithStake(Hash{key}, "192.0.2.1:9000", [48]byte{key}, 70, 5, false)
		set.SetRewardCoin(Hash{key}, Hash{key, 1})

		return set
	}
	disk, snapshot, empty := setOf(1), setOf(2), NewValidatorSet(nil)

	for name, tc := range map[string]struct {
		persisted *ValidatorSet // persisted is the set on disk, nil when there is none
		given     *ValidatorSet // given is the snapshot's set, nil when there is none
		want      *ValidatorSet // want is the live set the node must start from
	}{
		"fresh chain":            {want: founders},
		"disk":                   {persisted: disk, want: disk},
		"empty disk":             {persisted: empty, want: empty},
		"snapshot":               {given: snapshot, want: snapshot},
		"snapshot over the disk": {persisted: disk, given: snapshot, want: snapshot},
		"empty snapshot":         {persisted: disk, given: empty, want: empty},
	} {
		t.Run(name, func(t *testing.T) {
			db := newTestStorage(t)
			if tc.persisted != nil {
				newStore(db).saveCommitCursorBatch(3, []storage.KeyValue{{Key: liveValidatorsKey, Value: encodeLiveValidators(tc.persisted)}})
			}
			var opts []Option
			if tc.given != nil {
				opts = append(opts, WithSyncedValidators(tc.given.All()))
			}

			dag := openFounded(t, db, founders, opts...)
			if !bytes.Equal(encodeLiveValidators(dag.validators), encodeLiveValidators(tc.want)) {
				t.Errorf("live set of %d validators, want the %d of its source", dag.validators.Len(), tc.want.Len())
			}
			if !bytes.Equal(committeeOf(t, dag, 0), encodeHolderSnapshot(founders)) {
				t.Error("the committee of epoch 0 followed the live set")
			}
		})
	}
}
