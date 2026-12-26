package consensus

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"testing"

	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// newTrackerTestStorage creates a temporary storage for tracker tests.
func newTrackerTestStorage(t *testing.T) *storage.Storage {
	t.Helper()

	dir, err := os.MkdirTemp("", "tracker_test_*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	t.Cleanup(func() { os.RemoveAll(dir) })

	db, err := storage.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}

	t.Cleanup(func() { db.Close() })

	return db
}

// TestNewObjectTracker tests creating an empty tracker.
func TestNewObjectTracker(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	entries := ot.Export()
	if len(entries) != 0 {
		t.Fatalf("expected empty tracker, got %d entries", len(entries))
	}
}

// TestCheckAndUpdate_Success tests matching versions pass.
func TestCheckAndUpdate_Success(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})

	if !ot.checkAndUpdate(tx) {
		t.Fatal("expected success (version 0 matches default)")
	}
}

// TestCheckAndUpdate_VersionConflict tests mismatch fails.
func TestCheckAndUpdate_VersionConflict(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	ot.trackObject(objID, 5, 0, 0, 0, Hash{})

	tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})

	if ot.checkAndUpdate(tx) {
		t.Fatal("expected failure: version 0 != stored 5")
	}
}

// TestCheckAndUpdate_MutableVersionIncrement tests version bumped after success.
func TestCheckAndUpdate_MutableVersionIncrement(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})

	ot.checkAndUpdate(tx)

	if v := ot.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1, got %d", v)
	}
}

// TestCheckAndUpdate_ReadOnlyNotIncremented tests ReadObjects versions not bumped.
func TestCheckAndUpdate_ReadOnlyNotIncremented(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	readObj := Hash{0x01}
	mutObj := Hash{0x02}

	tx := buildTxWithMutables(t,
		[]objectRef{{id: readObj, version: 0}},
		[]objectRef{{id: mutObj, version: 0}},
	)

	ot.checkAndUpdate(tx)

	// Read object should still be at version 0
	if v := ot.getVersion(readObj); v != 0 {
		t.Fatalf("read object version: expected 0, got %d", v)
	}

	// Mutable object should be incremented
	if v := ot.getVersion(mutObj); v != 1 {
		t.Fatalf("mutable object version: expected 1, got %d", v)
	}
}

// TestCheckAndUpdate_UnknownObjectDefaultsZero tests missing key → version=0.
func TestCheckAndUpdate_UnknownObjectDefaultsZero(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	unknown := Hash{0xFF}

	if v := ot.getVersion(unknown); v != 0 {
		t.Fatalf("expected version 0 for unknown object, got %d", v)
	}
}

// TestTrackObject_StoresVersionAndReplication tests explicit creation tracking.
func TestTrackObject_StoresVersionAndReplication(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x42}
	ot.trackObject(objID, 1, 10, 0, 0, Hash{})

	if v := ot.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1, got %d", v)
	}

	if r := ot.getReplication(objID); r != 10 {
		t.Fatalf("expected replication 10, got %d", r)
	}
}

// TestTrackObject_GetReplication tests replication retrieval.
func TestTrackObject_GetReplication(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	// Singleton (replication=0)
	singleton := Hash{0x01}
	ot.trackObject(singleton, 1, 0, 0, 0, Hash{})

	if r := ot.getReplication(singleton); r != 0 {
		t.Fatalf("expected replication 0, got %d", r)
	}

	// Standard object
	standard := Hash{0x02}
	ot.trackObject(standard, 1, 50, 0, 0, Hash{})

	if r := ot.getReplication(standard); r != 50 {
		t.Fatalf("expected replication 50, got %d", r)
	}
}

// TestExportImport_Roundtrip tests export all, import to new tracker, verify.
func TestExportImport_Roundtrip(t *testing.T) {
	db1 := newTrackerTestStorage(t)
	ot1 := newObjectTracker(db1)

	obj1 := Hash{0x01}
	obj2 := Hash{0x02}
	obj3 := Hash{0x03}

	ot1.trackObject(obj1, 5, 10, 0, 0, Hash{})
	ot1.trackObject(obj2, 10, 20, 0, 0, Hash{})
	ot1.trackObject(obj3, 15, 0, 0, 0, Hash{})

	entries := ot1.Export()
	if len(entries) != 3 {
		t.Fatalf("expected 3 entries, got %d", len(entries))
	}

	db2 := newTrackerTestStorage(t)
	ot2 := newObjectTracker(db2)
	ot2.Import(entries)

	for _, e := range entries {
		if v := ot2.getVersion(e.ID); v != e.Version {
			t.Fatalf("id %x: expected version %d, got %d", e.ID[:4], e.Version, v)
		}

		if r := ot2.getReplication(e.ID); r != e.Replication {
			t.Fatalf("id %x: expected replication %d, got %d", e.ID[:4], e.Replication, r)
		}
	}
}

// TestExportImport_WithReplication tests replication preserved in roundtrip.
func TestExportImport_WithReplication(t *testing.T) {
	db1 := newTrackerTestStorage(t)
	ot1 := newObjectTracker(db1)

	objID := Hash{0xAA}
	ot1.trackObject(objID, 3, 42, 0, 0, Hash{})

	entries := ot1.Export()

	db2 := newTrackerTestStorage(t)
	ot2 := newObjectTracker(db2)
	ot2.Import(entries)

	if r := ot2.getReplication(objID); r != 42 {
		t.Fatalf("expected replication 42, got %d", r)
	}
}

// TestMultipleTransactions_SequentialVersions tests v0→v1→v2 across txs.
func TestMultipleTransactions_SequentialVersions(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}

	for i := uint64(0); i < 10; i++ {
		tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: i}})

		if !ot.checkAndUpdate(tx) {
			t.Fatalf("tx at version %d should succeed", i)
		}

		if v := ot.getVersion(objID); v != i+1 {
			t.Fatalf("after version %d: expected %d, got %d", i, i+1, v)
		}
	}
}

// TestConflictAfterIncrement tests second tx with old version fails.
func TestConflictAfterIncrement(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}

	tx1 := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})
	if !ot.checkAndUpdate(tx1) {
		t.Fatal("tx1 should succeed")
	}

	// tx2 with stale version 0 should fail
	tx2 := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})
	if ot.checkAndUpdate(tx2) {
		t.Fatal("tx2 should fail: version conflict")
	}

	// tx3 with correct version 1 should succeed
	tx3 := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 1}})
	if !ot.checkAndUpdate(tx3) {
		t.Fatal("tx3 should succeed with version 1")
	}
}

// TestMixedReadMutableObjects tests read + mutable in same tx.
func TestMixedReadMutableObjects(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	readObj := Hash{0x01}
	mutObj := Hash{0x02}

	// Both start at version 0
	tx := buildTxWithMutables(t,
		[]objectRef{{id: readObj, version: 0}},
		[]objectRef{{id: mutObj, version: 0}},
	)

	if !ot.checkAndUpdate(tx) {
		t.Fatal("tx should succeed")
	}

	// readObj stays at 0, mutObj bumped to 1
	if v := ot.getVersion(readObj); v != 0 {
		t.Fatalf("readObj: expected 0, got %d", v)
	}

	if v := ot.getVersion(mutObj); v != 1 {
		t.Fatalf("mutObj: expected 1, got %d", v)
	}
}

// TestTrackAllObjects tests that ALL committed tx objects are tracked.
func TestTrackAllObjects(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	// Track 100 objects
	for i := 0; i < 100; i++ {
		var id Hash
		id[0] = byte(i)
		id[1] = byte(i >> 8)
		ot.trackObject(id, 1, uint16(i%50), 0, 0, Hash{})
	}

	entries := ot.Export()
	if len(entries) != 100 {
		t.Fatalf("expected 100 entries, got %d", len(entries))
	}
}

// TestPebblePersistence tests close storage, reopen, verify data survives.
func TestPebblePersistence(t *testing.T) {
	dir, err := os.MkdirTemp("", "tracker_persist_*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}
	defer os.RemoveAll(dir)

	dbPath := filepath.Join(dir, "db")

	// Write data
	db1, err := storage.New(dbPath)
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}

	ot1 := newObjectTracker(db1)
	objID := Hash{0x42}
	ot1.trackObject(objID, 7, 25, 0, 0, Hash{})
	db1.Close()

	// Reopen and verify
	db2, err := storage.New(dbPath)
	if err != nil {
		t.Fatalf("reopen storage: %v", err)
	}
	defer db2.Close()

	ot2 := newObjectTracker(db2)

	if v := ot2.getVersion(objID); v != 7 {
		t.Fatalf("expected version 7 after reopen, got %d", v)
	}

	if r := ot2.getReplication(objID); r != 25 {
		t.Fatalf("expected replication 25 after reopen, got %d", r)
	}
}

// TestBatchImport_LargeDataset tests import 10k entries efficiently.
func TestBatchImport_LargeDataset(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	entries := make([]ObjectTrackerEntry, 10000)
	for i := range entries {
		var id Hash
		id[0] = byte(i)
		id[1] = byte(i >> 8)
		id[2] = byte(i >> 16)

		entries[i] = ObjectTrackerEntry{
			ID:          id,
			Version:     uint64(i + 1),
			Replication: uint16(i % 100),
		}
	}

	ot.Import(entries)

	// Spot check a few
	exported := ot.Export()
	if len(exported) != 10000 {
		t.Fatalf("expected 10000 entries, got %d", len(exported))
	}

	// Verify first entry
	if v := ot.getVersion(entries[0].ID); v != 1 {
		t.Fatalf("first entry: expected version 1, got %d", v)
	}

	// Verify last entry
	if v := ot.getVersion(entries[9999].ID); v != 10000 {
		t.Fatalf("last entry: expected version 10000, got %d", v)
	}
}

// TestCheckAndUpdate_EmptyTransaction tests tx with no object refs.
func TestCheckAndUpdate_EmptyTransaction(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	tx := buildTxWithMutables(t, nil, nil)

	if !ot.checkAndUpdate(tx) {
		t.Fatal("empty tx should succeed")
	}
}

// TestDeleteObject tests removing an object from the tracker.
func TestDeleteObject(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	ot.trackObject(objID, 5, 10, 0, 0, Hash{})

	if v := ot.getVersion(objID); v != 5 {
		t.Fatalf("expected version 5, got %d", v)
	}

	ot.deleteObject(objID)

	// After deletion, version should return 0 (default)
	if v := ot.getVersion(objID); v != 0 {
		t.Fatalf("expected version 0 after delete, got %d", v)
	}
}

// TestIncrementPreservesReplication tests that incrementing version preserves replication.
func TestIncrementPreservesReplication(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	ot.trackObject(objID, 0, 42, 0, 0, Hash{})

	tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})
	if !ot.checkAndUpdate(tx) {
		t.Fatal("tx should succeed")
	}

	// Version should be incremented, replication preserved
	if v := ot.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1, got %d", v)
	}

	if r := ot.getReplication(objID); r != 42 {
		t.Fatalf("expected replication 42 (preserved), got %d", r)
	}
}

// TestCommittedTxs verifies the tracker recognizes the transactions it recorded, and
// forgets those of an epoch without touching its neighbours'.
func TestCommittedTxs(t *testing.T) {
	ot := newObjectTracker(newTrackerTestStorage(t))
	hash := Hash{0xAA, 31: 0xBB}

	if ot.wasCommitted(3, hash) {
		t.Fatal("a transaction is recognized before it was recorded")
	}

	// 255 and 256 differ on two bytes: the epochs must keep their numeric order.
	epochs := []uint64{0, 3, 4, 255, 256}
	for _, epoch := range epochs {
		ot.markCommitted(epoch, hash)
	}

	if ot.wasCommitted(3, Hash{0xCC}) || ot.wasCommitted(5, hash) {
		t.Fatal("a transaction nobody recorded is recognized")
	}

	ot.forgetCommitted(3)
	ot.forgetCommitted(255)

	for _, epoch := range epochs {
		if got, want := ot.wasCommitted(epoch, hash), epoch != 3 && epoch != 255; got != want {
			t.Errorf("epoch %d: recognized=%v, want %v", epoch, got, want)
		}
	}
}

// TestForgetCommitted_WholeEpoch closes an epoch that saw thousands of transactions:
// none may be left, or a snapshot would carry them for good.
func TestForgetCommitted_WholeEpoch(t *testing.T) {
	ot := newObjectTracker(newTrackerTestStorage(t))
	for i := range uint64(5000) {
		ot.markCommitted(3, Hash(binary.BigEndian.AppendUint64(make([]byte, 24), i)))
	}

	ot.forgetCommitted(3)

	if left, err := CommittedTxs(ot.db); err != nil || len(left) != 0 {
		t.Errorf("%d transactions still remembered (%v)", len(left)/committedTxSize, err)
	}
}

// TestGetParent_Legacy18ByteValueDecodesAsFrozenKeyRoot verifies a
// pre-migration 18-byte tracker value (version+replication+fees only, no
// parent/child-count fields) decodes as KeyRoot with a zero parent and never
// panics.
func TestGetParent_Legacy18ByteValueDecodesAsFrozenKeyRoot(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x09}

	legacy := make([]byte, 18)
	binary.LittleEndian.PutUint64(legacy[:8], 3)
	binary.LittleEndian.PutUint16(legacy[8:10], 5)
	binary.LittleEndian.PutUint64(legacy[10:18], 100)
	if err := db.Set(ot.makeKey(objID), legacy); err != nil {
		t.Fatalf("seed legacy value: %v", err)
	}

	kind, parent, ok := ot.getParent(objID)
	if !ok {
		t.Fatal("expected object to be tracked")
	}
	if kind != keyRootKind {
		t.Fatalf("expected KeyRoot kind, got %d", kind)
	}
	if parent != (Hash{}) {
		t.Fatalf("expected zero parent, got %x", parent)
	}

	if c := ot.childCount(objID); c != 0 {
		t.Fatalf("expected zero child count for legacy value, got %d", c)
	}
}

// TestTrackObject_RoundtripNewLayout verifies the 55-byte layout round-trips
// an ObjectParent kind and parent through trackObject/getParent.
func TestTrackObject_RoundtripNewLayout(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x10}
	parentID := Hash{0x20}

	ot.trackObject(objID, 2, 5, 100, objectParentKind, parentID)

	kind, parent, ok := ot.getParent(objID)
	if !ok {
		t.Fatal("expected object to be tracked")
	}
	if kind != objectParentKind {
		t.Fatalf("expected ObjectParent kind, got %d", kind)
	}
	if parent != parentID {
		t.Fatalf("expected parent %x, got %x", parentID, parent)
	}
}

// TestChildCount_FollowsReparentChain verifies child-count bookkeeping
// through a create-under-object then reparent-to-key sequence: A is created
// under KeyRoot K, B is created under object A (childCount(A) becomes 1),
// then B is reparented to K (childCount(A) drops back to 0).
func TestChildCount_FollowsReparentChain(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	keyK := Hash{0xF0} // a KeyRoot: an account key, not a tracked object
	objA := Hash{0xA1}
	objB := Hash{0xB2}

	ot.trackObject(objA, 1, 0, 0, keyRootKind, keyK)
	ot.trackObject(objB, 1, 0, 0, objectParentKind, objA)

	if c := ot.childCount(objA); c != 1 {
		t.Fatalf("expected A to have 1 child after B is tracked, got %d", c)
	}

	ot.setParent(objB, keyRootKind, keyK)

	if c := ot.childCount(objA); c != 0 {
		t.Fatalf("expected A to have 0 children after B is reparented, got %d", c)
	}
}

// TestExportImport_PreservesParentAndChildCount verifies a round-trip through
// Export/Import carries the parent reference and child count.
func TestExportImport_PreservesParentAndChildCount(t *testing.T) {
	db1 := newTrackerTestStorage(t)
	ot1 := newObjectTracker(db1)

	keyK := Hash{0xF1}
	objA := Hash{0xA2}
	objB := Hash{0xB3}

	ot1.trackObject(objA, 1, 0, 0, keyRootKind, keyK)
	ot1.trackObject(objB, 1, 0, 0, objectParentKind, objA)

	entries := ot1.Export()

	db2 := newTrackerTestStorage(t)
	ot2 := newObjectTracker(db2)
	ot2.Import(entries)

	kind, parent, ok := ot2.getParent(objB)
	if !ok || kind != objectParentKind || parent != objA {
		t.Fatalf("expected B's parent preserved as ObjectParent(A), got kind=%d parent=%x ok=%v", kind, parent, ok)
	}

	if c := ot2.childCount(objA); c != 1 {
		t.Fatalf("expected A's child count preserved as 1, got %d", c)
	}
}

// TestDeleteObject_DecrementsParentChildCount verifies deleting a child
// object decrements its ObjectParent parent's child count.
func TestDeleteObject_DecrementsParentChildCount(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objA := Hash{0xA3}
	objB := Hash{0xB4}

	ot.trackObject(objA, 1, 0, 0, keyRootKind, Hash{})
	ot.trackObject(objB, 1, 0, 0, objectParentKind, objA)

	if c := ot.childCount(objA); c != 1 {
		t.Fatalf("expected A to have 1 child, got %d", c)
	}

	ot.deleteObject(objB)

	if c := ot.childCount(objA); c != 0 {
		t.Fatalf("expected A to have 0 children after B deleted, got %d", c)
	}
}

// TestGetParent_UnknownObject verifies an untracked object reports ok=false
// with zero-value kind and parent, never panicking.
func TestGetParent_UnknownObject(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	kind, parent, ok := ot.getParent(Hash{0xFE})
	if ok {
		t.Fatal("expected untracked object to report ok=false")
	}
	if kind != keyRootKind || parent != (Hash{}) {
		t.Fatalf("expected zero-value kind/parent, got kind=%d parent=%x", kind, parent)
	}
}

// TestSetParent_PreservesOtherFields verifies setParent changes only the
// parent reference, leaving version, replication, and fees untouched.
func TestSetParent_PreservesOtherFields(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0xC1}
	newParent := Hash{0xC2}

	ot.trackObject(objID, 7, 12, 500, keyRootKind, Hash{})

	ot.setParent(objID, objectParentKind, newParent)

	if v := ot.getVersion(objID); v != 7 {
		t.Fatalf("expected version preserved at 7, got %d", v)
	}
	if r := ot.getReplication(objID); r != 12 {
		t.Fatalf("expected replication preserved at 12, got %d", r)
	}
	if f := ot.getFees(objID); f != 500 {
		t.Fatalf("expected fees preserved at 500, got %d", f)
	}

	kind, parent, ok := ot.getParent(objID)
	if !ok || kind != objectParentKind || parent != newParent {
		t.Fatalf("expected new parent, got kind=%d parent=%x ok=%v", kind, parent, ok)
	}
}

// TestIncrementMutableObjects_PreservesParent verifies a version bump through
// checkAndUpdate does not disturb the object's parent reference or its
// parent's child count.
func TestIncrementMutableObjects_PreservesParent(t *testing.T) {
	db := newTrackerTestStorage(t)
	ot := newObjectTracker(db)

	objA := Hash{0xA5}
	parentID := Hash{0xA6}

	// parentID must itself be a tracked object before it can receive
	// child-count bookkeeping (an absent parent entry has no child-count
	// field to bump).
	ot.trackObject(parentID, 1, 0, 0, keyRootKind, Hash{})
	ot.trackObject(objA, 0, 0, 0, objectParentKind, parentID)

	tx := buildTxWithMutables(t, nil, []objectRef{{id: objA, version: 0}})
	if !ot.checkAndUpdate(tx) {
		t.Fatal("tx should succeed")
	}

	kind, parent, ok := ot.getParent(objA)
	if !ok || kind != objectParentKind || parent != parentID {
		t.Fatalf("expected parent preserved after version bump, got kind=%d parent=%x ok=%v", kind, parent, ok)
	}

	if c := ot.childCount(parentID); c != 1 {
		t.Fatalf("expected parent's child count unchanged at 1 after child's version bump, got %d", c)
	}
}

// checkAndUpdate checks a transaction's versions and advances them on a match,
// the two steps the commit path runs apart with its own checks in between.
func (ot *objectTracker) checkAndUpdate(tx *types.Transaction) bool {
	if !ot.checkVersions(tx) {
		return false
	}

	ot.advanceVersions(tx)

	return true
}
