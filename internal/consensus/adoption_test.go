package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/storage"
)

// TestAdoptedStateIsComplete kills a joining node after every write it issues, the
// adoption included, before it has committed any round of its own. Wherever the
// fingerprint is found, everything the node was given must be there too.
func TestAdoptedStateIsComplete(t *testing.T) {
	const epochLen, joinedAt = 4, 13
	network := [32]byte{0xF1}
	vals, vs := seededValidatorSet(4)

	src := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(epochLen), WithDeferredStart())
	t.Cleanup(func() { src.Close() })
	src.setCurrentEpoch(joinedAt / epochLen)
	src.epochHolders = src.freezeHolders(src.validators.All())
	src.committedMembers = memberSetOf(vals)
	_, given := src.ExportRegimeState()

	// The snapshot's live set: a founder that withdrew everything, and a registrant.
	live := stakedSet(append(keysOf(vals), Hash{0xAA}))
	live.SetSelfStake(vals[0].pubKey, 0)
	live.SetRewardCoin(Hash{0xAA}, Hash{0xBB})

	dir := t.TempDir()
	tracked := []ObjectTrackerEntry{{ID: Hash{7}, Version: 3}}
	joiner, stop := openJoiner(t, dir, vals, WithSyncedRegimeState(given), WithLastCommittedRound(joinedAt),
		WithImportData(nil, tracked), WithSyncedValidators(live.All()))
	next, _ := joiner.ExportRegimeState()
	joiner.AdoptState(network)
	stop()

	adopted := 0
	for i, write := range readLog(t, dir) {
		cut := cutLog(t, dir, write.end)
		if !isAdopted(t, cut, network) {
			continue
		}
		adopted++

		restarted, stop := openJoiner(t, cut, vals)
		cursor, kept := restarted.ExportRegimeState()
		if cursor != next || !bytes.Equal(kept, given) || restarted.tracker.getVersion(Hash{7}) != 3 {
			t.Errorf("killed after write %d (%s): adopted with cursor %d in epoch %d, want cursor %d in epoch %d",
				i+1, write.keys, cursor, restarted.currentEpoch, next, joinedAt/epochLen)
		}
		if !bytes.Equal(encodeLiveValidators(restarted.validators), encodeLiveValidators(live)) {
			t.Errorf("killed after write %d (%s): the live set is not the snapshot's", i+1, write.keys)
		}
		stop()
	}
	if adopted == 0 {
		t.Fatal("the adoption left no fingerprint")
	}
}

// isAdopted reports whether a data directory holds adopted state, which must then be
// that of the given network.
func isAdopted(t *testing.T, dir string, network [32]byte) bool {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer db.Close()

	id, ok := AdoptedNetwork(db)
	if ok && id != network {
		t.Errorf("adopted network %x, want %x", id, network)
	}

	return ok
}
