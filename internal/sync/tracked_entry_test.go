package sync

import (
	"bytes"
	"encoding/binary"
	"reflect"
	"slices"
	"strings"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// fullTrackerEntry returns the entry of a replicated object with every field set.
func fullTrackerEntry() consensus.ObjectTrackerEntry {
	return consensus.ObjectTrackerEntry{
		ID: consensus.Hash{0x01, 31: 0x01}, Version: 2, Replication: 3, Fees: 4, ParentKind: 1, Parent: consensus.Hash{31: 5}, ChildCount: 6,
		ContentHash: consensus.Hash{31: 7}, CreatedAt: 8, ModifiedAt: 9, Draw: 10, DrawEpoch: 11,
	}
}

// singletonTrackerEntry returns the entry of an object every node holds.
func singletonTrackerEntry() consensus.ObjectTrackerEntry {
	return consensus.ObjectTrackerEntry{ID: consensus.Hash{0x02, 31: 0x02}, Version: 3, Fees: 5, Parent: consensus.Hash{31: 0x0C}}
}

// trackedPairs lists the tracking entries db stores, key and value.
func trackedPairs(t *testing.T, db *storage.Storage) []string {
	t.Helper()

	return slices.DeleteFunc(storedPairs(t, db), func(pair string) bool { return !strings.HasPrefix(pair, "t:") })
}

// TestSnapshot_TrackedEntriesByteForByte joins a node from a snapshot. It must store the
// tracking entries of its source, byte for byte, the fields nothing fills included.
func TestSnapshot_TrackedEntriesByteForByte(t *testing.T) {
	source, st, sourceDB := newFingerprintTestTrio(t)
	source.ImportTrackerEntries([]consensus.ObjectTrackerEntry{fullTrackerEntry(), singletonTrackerEntry()})

	cut := source.ExportConsistentCut(10)
	defer cut.DBSnapshot.Close()
	data, err := CreateSnapshot(cut.DBSnapshot, 1, nil, nil, cut.TrackerEntries, st.ExportDomainsFrom(cut.DBSnapshot), 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	joined, _, joinedDB := newFingerprintTestTrio(t)
	snapshot, err := ApplySnapshot(joinedDB, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}
	entries, err := ExtractTrackerEntries(snapshot)
	if err != nil {
		t.Fatalf("ExtractTrackerEntries: %v", err)
	}
	joined.ImportTrackerEntries(entries)

	got, want := trackedPairs(t, joinedDB), trackedPairs(t, sourceDB)
	if len(want) != 2 || !slices.Equal(got, want) {
		t.Errorf("the joined node tracks %q, its source %q", got, want)
	}
}

// TestReservedFieldsSurvive changes each field of a full entry in turn. The snapshot
// must bring every one back, and its checksum and the fingerprint must both see the
// difference: nothing fills some of these fields, so no other test would.
func TestReservedFieldsSurvive(t *testing.T) {
	base := fullTrackerEntry()
	seenBy := func(entry consensus.ObjectTrackerEntry) (fingerprint, checksum [32]byte) {
		return hashTrackerEntriesSum(entry), [32]byte(types.GetRootAsSnapshot(snapshotOfEntry(entry), 0).ChecksumBytes())
	}
	baseFingerprint, baseChecksum := seenBy(base)

	for i := range reflect.TypeOf(base).NumField() {
		name := reflect.TypeOf(base).Field(i).Name
		if reflect.ValueOf(base).Field(i).IsZero() {
			t.Fatalf("field %s is not set: the test does not cover it", name)
		}

		variant := base
		changeField(reflect.ValueOf(&variant).Elem().Field(i))

		fingerprint, checksum := seenBy(variant)
		if fingerprint == baseFingerprint {
			t.Errorf("two nodes that differ by %s have the same fingerprint", name)
		}
		if checksum == baseChecksum {
			t.Errorf("two snapshots that differ by %s have the same checksum", name)
		}

		entries, err := ExtractTrackerEntries(types.GetRootAsSnapshot(snapshotOfEntry(variant), 0))
		if err != nil || len(entries) != 1 || entries[0] != variant {
			t.Errorf("%s: read back as %+v (%v), want %+v", name, entries, err, variant)
		}
	}
}

// changeField gives a field of a tracking entry another value.
func changeField(field reflect.Value) {
	if field.Kind() == reflect.Array {
		field = field.Index(0)
	}

	field.SetUint(field.Uint() + 1)
}

// snapshotOfEntry builds a snapshot that carries one tracking entry.
func snapshotOfEntry(entry consensus.ObjectTrackerEntry) []byte {
	return buildSnapshot(1, nil, nil, nil, []consensus.ObjectTrackerEntry{entry}, nil, 0, 0, 0, nil, nil)
}

// resized returns a snapshot of entry in which one byte field claims another length.
func resized(t *testing.T, entry consensus.ObjectTrackerEntry, field []byte, length int) []byte {
	t.Helper()

	data := snapshotOfEntry(entry)
	at := bytes.Index(data, field)
	if at < 4 || binary.LittleEndian.Uint32(data[at-4:]) != uint32(len(field)) {
		t.Fatal("the snapshot does not hold this field")
	}
	binary.LittleEndian.PutUint32(data[at-4:], uint32(length))

	return data
}

// withoutHolders returns a snapshot of entry in which the object claims to be a
// singleton and still has the fields of a replicated one.
func withoutHolders(t *testing.T, entry consensus.ObjectTrackerEntry) []byte {
	t.Helper()

	data := snapshotOfEntry(entry)

	var stored types.ObjectVersion
	if !types.GetRootAsSnapshot(data, 0).ObjectVersions(&stored, 0) || !stored.MutateReplication(0) {
		t.Fatal("cannot change the replication")
	}

	return data
}

// TestApplySnapshot_RefusesOtherLengths gives each byte field of a tracking entry a
// length that is not its own. Read as zeros, the entry would be one no other node has.
func TestApplySnapshot_RefusesOtherLengths(t *testing.T) {
	entry := fullTrackerEntry()
	fields := entry.ReplicatedFields()

	for name, data := range map[string][]byte{
		"object ID":                         resized(t, entry, entry.ID[:], len(entry.ID)-1),
		"parent":                            resized(t, entry, entry.Parent[:], len(entry.Parent)-1),
		"replicated fields":                 resized(t, entry, fields, len(fields)-1),
		"replicated fields left out":        resized(t, entry, fields, 0),
		"replicated fields without holders": withoutHolders(t, entry),
	} {
		db, cleanup := createTestStorage(t)

		if _, err := ApplySnapshot(db, data); err == nil || strings.Contains(err.Error(), "checksum mismatch") {
			t.Errorf("%s: want the length refused, got %v", name, err)
		}
		if keys := storedKeys(t, db); len(keys) != 0 {
			t.Errorf("%s: a refused snapshot wrote %q", name, keys)
		}

		cleanup()
	}
}
