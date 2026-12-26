package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/storage"
)

// TestJoinedEpochSurvivesARestart joins in the middle of an epoch, commits one
// ordinary round and dies. The node resumes from its own disk, so the epoch it was
// given must be there with the cursor: resuming in the genesis epoch, it would
// decide every following round against validators nobody else uses.
func TestJoinedEpochSurvivesARestart(t *testing.T) {
	const epochLen, joinedAt = 4, 13
	vals, vs := seededValidatorSet(4)

	src := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(epochLen), WithDeferredStart())
	t.Cleanup(func() { src.Close() })
	src.setCurrentEpoch(joinedAt / epochLen)
	src.epochHolders = src.freezeHolders(src.validators.All())
	src.prevEpochHolders = src.freezeHolders(NewValidatorSet(keysOf(vals[:3])).All())
	src.nextEpochHolders = src.epochHolders
	src.publishEpochMirror()
	src.committedMembers = memberSetOf(vals)
	src.producedMembers = memberSetOf(vals[:2])
	src.epochFees = map[uint64]uint64{joinedAt / epochLen: 700}
	_, given := src.ExportRegimeState()

	dir := t.TempDir()
	joiner, stop := openJoiner(t, dir, vals, WithSyncedRegimeState(given), WithLastCommittedRound(joinedAt), WithIssuanceRate(4321))
	requireSameCommittees(t, joiner, src)
	joiner.store.ledger.Begin()
	joiner.advanceCommitCursor(joinedAt)
	joiner.store.ledger.Commit()
	stop()

	restarted, stop := openJoiner(t, dir, vals)
	defer stop()
	cursor, kept := restarted.ExportRegimeState()
	if cursor != joinedAt+1 {
		t.Fatalf("restarted at cursor %d, want %d", cursor, joinedAt+1)
	}
	if !bytes.Equal(kept, given) {
		t.Errorf("restarted in epoch %d with holders %v, want epoch %d as it was given", restarted.currentEpoch, restarted.epochHolders, src.currentEpoch)
	}
	requireSameCommittees(t, restarted, src)
	if restarted.issuanceRateMicro != 4321 {
		t.Errorf("restarted with issuance rate %d, want the one it was given", restarted.issuanceRateMicro)
	}
}

// requireSameCommittees checks a node weighs the previous epoch, its own and the next one
// against the same committees as another node.
func requireSameCommittees(t *testing.T, got, want *DAG) {
	t.Helper()

	for epoch := want.currentEpoch - 1; epoch <= want.currentEpoch+1; epoch++ {
		has, okHas := got.HoldersForEpoch(epoch)
		needs, okNeeds := want.HoldersForEpoch(epoch)
		if !okNeeds || !okHas || !bytes.Equal(encodeHolderSnapshot(has), encodeHolderSnapshot(needs)) {
			t.Errorf("epoch %d: committee %v (known %v), want %v (known %v)", epoch, has, okHas, needs, okNeeds)
		}
	}
}

// openJoiner opens a DAG over a data directory, its loops held back. stop closes
// both, as a restart needs.
func openJoiner(t *testing.T, dir string, vals []testValidator, opts ...Option) (d *DAG, stop func()) {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	opts = append(opts, WithEpochLength(4), WithDeferredStart())
	d = New(db, NewValidatorSet(keysOf(vals)), nil, testSystemPod, 0, vals[0].privKey, nil, opts...)

	return d, func() {
		d.Close()
		db.Close()
	}
}

// memberSetOf returns the set of the given validators' keys.
func memberSetOf(vals []testValidator) map[Hash]bool {
	members := make(map[Hash]bool, len(vals))
	for _, v := range vals {
		members[v.pubKey] = true
	}

	return members
}
