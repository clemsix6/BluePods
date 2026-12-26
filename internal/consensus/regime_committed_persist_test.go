package consensus

import (
	"bytes"
	"sort"
	"testing"

	"BluePods/internal/storage"
)

// sortedSetKeys returns a validator set's pubkeys sorted ascending, so two frozen
// committees compare independently of set iteration order.
func sortedSetKeys(set *ValidatorSet) []Hash {
	if set == nil {
		return nil
	}

	keys := make([]Hash, 0, set.Len())
	for _, v := range set.All() {
		keys = append(keys, v.Pubkey)
	}

	sort.Slice(keys, func(i, j int) bool {
		return bytes.Compare(keys[i][:], keys[j][:]) < 0
	})

	return keys
}

// TestRestartRefreezesFullCommitteePastBoundary asserts that a node restarted in an
// epoch past the genesis epoch refreezes the SAME committee at the next boundary as
// it held before the restart. The committed member set drives the freeze, so it must
// survive a restart: without durable persistence it comes back as the founders alone,
// and the next boundary freezes a committee without whoever registered since: a durable
// fork of the execution shard, routed reads, and BLS quorum resolution.
func TestRestartRefreezesFullCommitteePastBoundary(t *testing.T) {
	vals, vs := seededValidatorSet(4)
	const epochLen = 4

	dir := t.TempDir()

	// Phase 1: drive commits across the first boundary (epoch 1), freezing the full
	// four-member committee, and persist everything to the data dir.
	db1, err := storage.New(dir)
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}

	dag1 := newPersistDAG(t, db1, vals, vs, WithEpochLength(epochLen))
	spine := buildTaggedSpine(t, vals, 5) // crosses the round-4 boundary
	ingest(dag1, spine, roundIndices(0, 6, len(vals)))
	dag1.checkCommits()

	if dag1.Epoch() != 1 {
		t.Fatalf("pre-restart node did not cross the first boundary: epoch=%d", dag1.Epoch())
	}

	committeeBefore := sortedSetKeys(dag1.epochHolders)
	if len(committeeBefore) != len(vals) {
		t.Fatalf("pre-restart committee is not the full set: got %d want %d", len(committeeBefore), len(vals))
	}
	dag1.Close()
	db1.Close()

	// Phase 2: restart over the same data dir. The live set is rebuilt from durable
	// state exactly as the node does (LoadLiveValidators). A single founder is given, so
	// the other members can only come from the restored set.
	db2, err := storage.New(dir)
	if err != nil {
		t.Fatalf("reopen storage: %v", err)
	}
	defer db2.Close()

	restored := LoadLiveValidators(db2)
	if len(restored) != len(vals) {
		t.Fatalf("live validator set not restored from durable state: %+v", restored)
	}

	dag2 := New(db2, stakedSet(keysOf(vals[:1])), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(epochLen), WithListenerMode(), WithSyncedValidators(restored))
	defer dag2.Close() // before db2, which its loops read

	// Cross the next boundary and read the frozen committee under the same lock.
	dag2.commitMu.Lock()
	dag2.transitionEpoch(2 * epochLen)
	committeeAfter := sortedSetKeys(dag2.epochHolders)
	dag2.commitMu.Unlock()

	if !equalHashes(committeeBefore, committeeAfter) {
		t.Fatalf("restart in epoch >= 1 froze a divergent committee past the boundary:\n before=%x\n after=%x",
			committeeBefore, committeeAfter)
	}
}

// TestSyncAdoptsFullCommitteePastBoundary asserts that a node synced past the genesis
// epoch adopts the source's network-uniform committed member set and freezes the SAME
// committee at the next boundary. The sync snapshot must carry the committed set: a
// joiner that instead rebuilds it locally from the first committed registration it
// observes holds a partial set and freezes a joiner-only committee at the boundary —
// a durable fork from the rest of the network.
func TestSyncAdoptsFullCommitteePastBoundary(t *testing.T) {
	vals, vs := seededValidatorSet(4)
	const epochLen = 4

	// A source already past the first boundary (epoch 1) with the full
	// four-member committee committed.
	src := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(epochLen))
	t.Cleanup(func() { src.Close() })

	src.commitMu.Lock()
	src.setCurrentEpoch(1)
	src.epochHolders = snapshotOf(src.validators)
	src.prevEpochHolders = snapshotOf(src.validators)
	committeeSource := sortedSetKeys(src.epochHolders)
	src.commitMu.Unlock()

	_, blob := src.ExportRegimeState()

	// A joiner boots fresh and installs the sync-carried regime state.
	joiner := New(newTestStorage(t), stakedSet(keysOf(vals[:1])), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(epochLen), WithSyncedRegimeState(blob), WithLastCommittedRound(5),
		WithSyncedValidators(vs.All()))
	t.Cleanup(func() { joiner.Close() })

	joiner.commitMu.Lock()
	// A synced node past the genesis epoch rebuilt its committed set from the first
	// committed registration it observed, holding a partial set. Mimic that single
	// observation so the boundary freeze reflects what such a node would hold.
	joiner.recordCommittedMember(vals[1].pubKey)

	// Cross the next boundary and read the frozen committee under the same lock.
	joiner.transitionEpoch(2 * epochLen)
	committeeAfter := sortedSetKeys(joiner.epochHolders)
	joiner.commitMu.Unlock()

	if len(committeeSource) != len(vals) {
		t.Fatalf("source committee is not the full set: got %d want %d", len(committeeSource), len(vals))
	}
	if !equalHashes(committeeSource, committeeAfter) {
		t.Fatalf("sync in epoch >= 1 froze a divergent committee past the boundary:\n source=%x\n joiner=%x",
			committeeSource, committeeAfter)
	}
}
