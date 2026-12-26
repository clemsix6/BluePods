package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/storage"
)

// TestAdoptedMarkMeansACompleteState kills a joining node after every write it
// issues, the adoption included, before it has committed any round of its own.
// Wherever the mark is found, everything the node was given must be there too.
func TestAdoptedMarkMeansACompleteState(t *testing.T) {
	const epochLen, joinedAt = 4, 13
	vals, vs := seededValidatorSet(4)

	src := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(epochLen), WithDeferredStart())
	t.Cleanup(func() { src.Close() })
	src.setCurrentEpoch(joinedAt / epochLen)
	src.epochHolders = src.freezeHolders(src.validators.All())
	src.committedMembers = memberSetOf(vals)
	_, given := src.ExportRegimeState()

	dir := t.TempDir()
	tracked := []ObjectTrackerEntry{{ID: Hash{7}, Version: 3}}
	joiner, stop := openJoiner(t, dir, vals, WithSyncedRegimeState(given), WithLastCommittedRound(joinedAt), WithImportData(nil, tracked))
	next, _ := joiner.ExportRegimeState()
	joiner.AdoptState()
	stop()

	marked := 0
	for i, write := range readLog(t, dir) {
		cut := cutLog(t, dir, write.end)
		if !isMarkedAdopted(t, cut) {
			continue
		}
		marked++

		restarted, stop := openJoiner(t, cut, vals)
		cursor, kept := restarted.ExportRegimeState()
		if cursor != next || !bytes.Equal(kept, given) || restarted.tracker.getVersion(Hash{7}) != 3 {
			t.Errorf("killed after write %d (%s): marked adopted with cursor %d in epoch %d, want cursor %d in epoch %d",
				i+1, write.keys, cursor, restarted.currentEpoch, next, joinedAt/epochLen)
		}
		stop()
	}
	if marked == 0 {
		t.Fatal("the adoption left no mark")
	}
}

// isMarkedAdopted reports whether a data directory carries the adopted mark. When
// it does, the node must resume from it rather than join again.
func isMarkedAdopted(t *testing.T, dir string) bool {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer db.Close()

	mark, _ := db.Get(stateAdoptedKey)
	if len(mark) > 0 && !HasAdoptedState(db) {
		t.Error("a directory marked adopted would join again")
	}

	return len(mark) > 0
}
