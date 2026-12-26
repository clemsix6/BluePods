package sync

import (
	"bytes"
	"testing"

	"BluePods/internal/state"
	"BluePods/internal/types"
)

// lookalikeIDs returns object IDs beginning like the storage keys of other data.
// An ID is a hash its creator can pick by retrying, so any of them can exist.
func lookalikeIDs() [][32]byte {
	var ids [][32]byte
	for _, prefix := range []string{"v:", "r:", "m:", "t:", "d:", "c:", "o:", "vc/", "vq/", "fault/", "objsig:", "m:commitCursor"} {
		id := [32]byte(bytes.Repeat([]byte{0x7f}, 32))
		copy(id[:], prefix)
		ids = append(ids, id)
	}

	return ids
}

// TestSnapshotCarriesObjectsWhateverTheirID hands a new node a snapshot holding
// objects whose IDs look like other storage keys: it must receive every one of
// them, and still tell them apart from the data they look like.
func TestSnapshotCarriesObjectsWhateverTheirID(t *testing.T) {
	source, cleanupSource := createTestStorage(t)
	defer cleanupSource()

	st := state.New(source, nil)
	for _, id := range lookalikeIDs() {
		st.SetObject(buildTestObject(id, 3, id[:]))
	}
	st.SetDomainLeaf("alpha", lookalikeIDs()[0], [32]byte{1}, 9)
	st.SetTotalSupply(77)

	data, err := CreateSnapshot(source, 5, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}
	if got, want := types.GetRootAsSnapshot(data, 0).ObjectsLength(), len(lookalikeIDs()); got != want {
		t.Errorf("snapshot carries %d objects, want %d", got, want)
	}

	target, cleanupTarget := createTestStorage(t)
	defer cleanupTarget()
	if _, err := ApplySnapshot(target, data); err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	received := state.New(target, nil)
	for _, id := range lookalikeIDs() {
		if !bytes.Equal(received.GetObject(id), st.GetObject(id)) {
			t.Errorf("object %q did not reach the new node", id[:8])
		}
	}
	if got, want := len(storedKeys(t, target)), len(lookalikeIDs()); got != want {
		t.Errorf("applying %d objects wrote %d keys", want, got)
	}
	if entries := received.ExportDomains(); len(entries) != 0 {
		t.Errorf("an object passed for a domain: %v", entries)
	}
}

// TestFingerprintCoversObjectsWhateverTheirID changes the content of each such
// object on one node: the convergence check must see it.
func TestFingerprintCoversObjectsWhateverTheirID(t *testing.T) {
	dag, st := newFingerprintTestPair(t)
	for _, id := range lookalikeIDs() {
		st.SetObject(buildTestObject(id, 0, []byte("same everywhere")))
		dag.TrackObject(id, 0, 0, 0, 0, [32]byte{}, [32]byte{})
	}

	before := ComputeFingerprint(dag, st).Checksum
	for _, id := range lookalikeIDs() {
		st.SetObject(buildTestObject(id, 0, []byte("different here")))
		after := ComputeFingerprint(dag, st).Checksum
		if after == before {
			t.Errorf("object %q diverged and the fingerprint did not change", id[:8])
		}
		before = after
	}
}
