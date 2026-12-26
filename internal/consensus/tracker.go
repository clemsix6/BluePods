package consensus

import (
	"fmt"

	"BluePods/internal/logger"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// trackerKeyPrefix is the Pebble key prefix for tracker entries.
var trackerKeyPrefix = []byte("t:")

const (
	// keyRootKind marks a parent reference as an Ed25519 public key: the
	// object is owned directly by an account, not by another tracked object.
	// Matches parent_kind=0 in types/object.fbs.
	keyRootKind byte = 0

	// objectParentKind marks a parent reference as another tracked object's
	// ID: the object is a child in the parent/child object hierarchy, and its
	// parent's child count is maintained by this tracker. Matches
	// parent_kind=1 in types/object.fbs.
	objectParentKind byte = 1
)

// objectTracker keeps the tracking entry of every object, from committed
// transactions. It reads and writes whole entries, so changing one field cannot lose
// another. Persisted to Pebble with "t:" prefix.
type objectTracker struct {
	db *storage.Ledger // db is the ledger entries are stored in
}

// newObjectTracker creates an object tracker backed by the given storage. It
// writes through the ledger, so a round's effects land whole or not at all.
func newObjectTracker(db *storage.Storage) *objectTracker {
	return &objectTracker{db: db.Ledger()}
}

// checkVersions verifies all object versions match expected values.
func (ot *objectTracker) checkVersions(tx *types.Transaction) bool {
	if !ot.checkRefList(tx, false) {
		logger.Debug("version mismatch on read refs", "count", tx.ReadRefsLength())
		return false
	}

	if !ot.checkRefList(tx, true) {
		logger.Debug("version mismatch on mutable refs", "count", tx.MutableRefsLength())
		return false
	}

	return true
}

// checkRefList verifies versions for a list of ObjectRef references.
func (ot *objectTracker) checkRefList(tx *types.Transaction, mutable bool) bool {
	var count int
	if mutable {
		count = tx.MutableRefsLength()
	} else {
		count = tx.ReadRefsLength()
	}

	var ref types.ObjectRef

	for i := 0; i < count; i++ {
		if mutable {
			tx.MutableRefs(&ref, i)
		} else {
			tx.ReadRefs(&ref, i)
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			// Domain refs have no ID — skip them (version tracking is by object ID)
			if len(ref.Domain()) > 0 {
				continue
			}
			// Malformed standard ref — reject transaction
			return false
		}

		var objectID Hash
		copy(objectID[:], idBytes)

		expectedVersion := ref.Version()
		currentVersion := ot.getVersion(objectID)

		if currentVersion != expectedVersion {
			return false
		}
	}

	return true
}

// advanceVersions moves each mutable object one past the version the transaction
// declares, and changes nothing else. The caller has already matched the declared
// versions against the tracker (checkVersions). Counting from the declared version, as
// the state layer does for the stored body, keeps the two in step even when a
// transaction names the same object twice.
func (ot *objectTracker) advanceVersions(tx *types.Transaction) {
	var ref types.ObjectRef

	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			// Domain refs have no ID — skip them
			if len(ref.Domain()) > 0 {
				continue
			}
			continue
		}

		var objectID Hash
		copy(objectID[:], idBytes)

		ot.update(objectID, func(t *tracked) { t.version = ref.Version() + 1 })
	}
}

// get returns an object's tracking entry, and whether the object is tracked at all.
// An entry that does not decode means a damaged directory, on which no node may keep
// computing: it stops the node.
func (ot *objectTracker) get(objectID Hash) (tracked, bool) {
	value, err := ot.db.Get(ot.makeKey(objectID))
	if err != nil || value == nil {
		return tracked{}, false
	}

	return ot.decode(objectID, value), true
}

// decode reads the stored entry of an object, and stops the node when it is damaged.
func (ot *objectTracker) decode(objectID Hash, value []byte) tracked {
	entry, err := decodeTracked(value)
	if err != nil {
		storage.StopOnDamage(fmt.Errorf("object %x:\n%w", objectID, err))
	}

	return entry
}

// put stores an object's whole tracking entry.
func (ot *objectTracker) put(objectID Hash, entry tracked) {
	_ = ot.db.Set(ot.makeKey(objectID), entry.encode())
}

// update applies change to an object's tracking entry, blank when the object was not
// tracked, then moves the child counts if its parent is another one.
func (ot *objectTracker) update(objectID Hash, change func(t *tracked)) {
	old, existed := ot.get(objectID)

	entry := old
	change(&entry)
	ot.put(objectID, entry)

	ot.rebindChildCount(existed, old.parentKind, old.parent, entry.parentKind, entry.parent)
}

// getVersion returns the current version of an object, 0 if it is not tracked.
func (ot *objectTracker) getVersion(objectID Hash) uint64 {
	entry, _ := ot.get(objectID)

	return entry.version
}

// getReplication returns the replication factor of an object, 0 if it is not tracked.
func (ot *objectTracker) getReplication(objectID Hash) uint16 {
	entry, _ := ot.get(objectID)

	return entry.replication
}

// getFees returns the storage deposit of an object, 0 if it is not tracked.
func (ot *objectTracker) getFees(objectID Hash) uint64 {
	entry, _ := ot.get(objectID)

	return entry.fees
}

// getParent returns the parent kind and bytes of an object, and whether the object is
// tracked at all.
func (ot *objectTracker) getParent(objectID Hash) (kind byte, parent Hash, ok bool) {
	entry, ok := ot.get(objectID)

	return entry.parentKind, entry.parent, ok
}

// childCount returns the number of ObjectParent children currently tracked under
// parentID.
func (ot *objectTracker) childCount(parentID Hash) uint32 {
	entry, _ := ot.get(parentID)

	return entry.childCount
}

// setParent changes an object's parent reference, and the child counts with it.
func (ot *objectTracker) setParent(objectID Hash, kind byte, parent Hash) {
	ot.update(objectID, func(t *tracked) { t.parentKind, t.parent = kind, parent })
}

// setContentHash changes the content hash of a tracked replicated object. A singleton
// has none here: its body, which every node holds, gives it.
func (ot *objectTracker) setContentHash(objectID, hash Hash) {
	entry, existed := ot.get(objectID)
	if !existed || entry.replication == 0 {
		return
	}

	entry.contentHash = hash
	ot.put(objectID, entry)
}

// forgetContentHashes zeroes the content hash of every replicated object a
// transaction names as mutable.
func (ot *objectTracker) forgetContentHashes(tx *types.Transaction) {
	for id := range mutableRefIDSet(tx) {
		ot.setContentHash(id, Hash{})
	}
}

// rebindChildCount adjusts the old and new parent's child counts when an
// object's parent edge changes from (oldKind, oldParent) to (newKind,
// newParent). A brand new object (existed=false) only adds the new edge; an
// existing object removes the old edge and adds the new one, and does
// nothing when the edge is unchanged. KeyRoot parents receive no bookkeeping
// (see adjustChildCount).
func (ot *objectTracker) rebindChildCount(existed bool, oldKind byte, oldParent Hash, newKind byte, newParent Hash) {
	if existed {
		if oldKind == newKind && oldParent == newParent {
			return
		}

		ot.adjustChildCount(oldKind, oldParent, -1)
	}

	ot.adjustChildCount(newKind, newParent, 1)
}

// adjustChildCount changes parentID's own child-count field by delta. KeyRoot
// parents are keys, not tracked objects — their children are enumerated
// later from the index, not counted here — so they receive no bookkeeping.
// An ObjectParent parent absent from the tracker is left untouched.
func (ot *objectTracker) adjustChildCount(kind byte, parentID Hash, delta int32) {
	if kind != objectParentKind {
		return
	}

	parent, found := ot.get(parentID)
	if !found {
		return
	}

	parent.childCount = uint32(int64(parent.childCount) + int64(delta))
	ot.put(parentID, parent)
}

// deleteObject removes an object from the tracker, decrementing its
// ObjectParent parent's child count (a KeyRoot parent receives no
// bookkeeping).
func (ot *objectTracker) deleteObject(objectID Hash) {
	kind, parent, existed := ot.getParent(objectID)

	_ = ot.db.Delete(ot.makeKey(objectID))

	if existed {
		ot.adjustChildCount(kind, parent, -1)
	}
}

// Export returns all tracked objects for snapshot serialization.
func (ot *objectTracker) Export() []ObjectTrackerEntry {
	var entries []ObjectTrackerEntry

	_ = ot.each(func(entry ObjectTrackerEntry) error {
		entries = append(entries, entry)
		return nil
	})

	return entries
}

// each calls fn for every tracked object, in ID order. It stops at the first error
// fn returns, and returns it.
func (ot *objectTracker) each(fn func(entry ObjectTrackerEntry) error) error {
	return ot.db.IteratePrefix(trackerKeyPrefix, func(key, value []byte) error {
		if len(key) != len(trackerKeyPrefix)+32 {
			return nil
		}

		id := Hash(key[len(trackerKeyPrefix):])

		return fn(newObjectTrackerEntry(id, ot.decode(id, value)))
	})
}

// Import loads tracker entries from snapshot data, writing each one verbatim. The
// source tracker already computed a consistent child count for every entry,
// so Import does not recompute bookkeeping from the imported parent edges.
func (ot *objectTracker) Import(entries []ObjectTrackerEntry) {
	pairs := make([]storage.KeyValue, len(entries))

	for i, entry := range entries {
		pairs[i] = storage.KeyValue{
			Key:   ot.makeKey(entry.ID),
			Value: entry.tracked().encode(),
		}
	}

	_ = ot.db.SetBatch(pairs)
}

// makeKey builds the Pebble key for an object: "t:" + objectID (34 bytes total).
func (ot *objectTracker) makeKey(objectID Hash) []byte {
	key := make([]byte, len(trackerKeyPrefix)+32)
	copy(key, trackerKeyPrefix)
	copy(key[len(trackerKeyPrefix):], objectID[:])
	return key
}
