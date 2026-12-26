package sync

import (
	"crypto/ed25519"
	"slices"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// snapshotOf serializes the state a source node holds, the way it serves it to a
// joining node.
func snapshotOf(t *testing.T, round uint64, objects ...[]byte) []byte {
	t.Helper()

	source, cleanup := createTestStorage(t)
	defer cleanup()

	st := state.New(source, nil)
	for _, object := range objects {
		st.SetObject(object)
	}

	data, err := CreateSnapshot(source, round, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	return data
}

// apply applies a snapshot, which must be accepted.
func apply(t *testing.T, db *storage.Storage, data []byte) {
	t.Helper()

	if _, err := ApplySnapshot(db, data); err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}
}

// TestSnapshotReplacesARefusedJoin joins twice in the same data directory. The
// first join went as far as writing all of its state, and was refused. Nothing of
// it may be left once the second snapshot is applied, or this node alone would
// hold state no other node has.
func TestSnapshotReplacesARefusedJoin(t *testing.T) {
	validator, delegator := [32]byte{1}, [32]byte{2}
	kept, withdrawn := [32]byte{0x10}, [32]byte{0x20}

	position := (&types.ObjectT{
		Id:      withdrawn[:],
		Version: 1,
		Owner:   delegator[:],
		Content: append(validator[:], 9, 0, 0, 0, 0, 0, 0, 0),
		Kind:    types.ObjectKindDelegation,
	}).Encode()
	first := snapshotOf(t, 5, buildTestObject(kept, 1, []byte("old")), position)
	second := snapshotOf(t, 9, buildTestObject(kept, 2, []byte("new")))

	joined, cleanup := createTestStorage(t)
	defer cleanup()
	apply(t, joined, first)

	refused := state.New(joined, nil)
	if len(refused.DelegationsFor(validator)) != 1 {
		t.Fatal("the first snapshot carries no delegation: the test proves nothing")
	}
	refused.SetTotalSupply(500)
	refused.SetDomainLeaf("alpha", kept, delegator, 3)
	dag := consensus.New(joined, consensus.NewValidatorSet(nil), nil, consensus.Hash{}, 0, ed25519.NewKeyFromSeed(make([]byte, 32)), nil, consensus.WithListenerMode())
	dag.TrackObject(withdrawn, 1, 0, 0, 0, delegator)
	dag.AdoptState([32]byte{0xF1})
	dag.Close()
	if _, ok := consensus.AdoptedNetwork(joined); !ok {
		t.Fatal("the directory has no fingerprint: the test proves nothing")
	}

	apply(t, joined, second)

	fresh, cleanupFresh := createTestStorage(t)
	defer cleanupFresh()
	apply(t, fresh, second)

	want := storedKeys(t, fresh)
	for _, key := range storedKeys(t, joined) {
		if !slices.Contains(want, key) {
			t.Errorf("%q is left from the refused join", key)
		}
	}
	if left := state.New(joined, nil).DelegationsFor(validator); len(left) != 0 {
		t.Errorf("a withdrawn delegation still counts in the reward split: %v", left)
	}
}
