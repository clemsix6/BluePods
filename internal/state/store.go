package state

import (
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// Hash is a 32-byte identifier.
type Hash [32]byte

// objectKeyPrefix is the storage key prefix of objects. An object ID can take any
// value, so without a prefix of its own an object could sit under, or pass for,
// the key of other data.
var objectKeyPrefix = []byte("o:")

// ObjectKey returns the storage key of an object.
func ObjectKey(id [32]byte) []byte {
	return append(append(make([]byte, 0, len(objectKeyPrefix)+len(id)), objectKeyPrefix...), id[:]...)
}

// IterateObjects calls fn for each object readable from src, in ID order. data is
// only valid during the call. It stops at the first error fn returns, and returns
// it.
func IterateObjects(src prefixIterator, fn func(id [32]byte, data []byte) error) error {
	return src.IteratePrefix(objectKeyPrefix, func(key, value []byte) error {
		return fn([32]byte(key[len(objectKeyPrefix):]), value)
	})
}

// objectStore holds objects indexed by ID, backed by persistent storage.
type objectStore struct {
	db *storage.Ledger // db is the ledger objects are stored in
}

// newObjectStore creates an object store backed by the given ledger.
func newObjectStore(db *storage.Ledger) *objectStore {
	return &objectStore{db: db}
}

// get retrieves an object by ID. Returns nil if not found.
func (s *objectStore) get(id Hash) []byte {
	data, _ := s.db.Get(ObjectKey(id))

	return data
}

// set stores an object.
func (s *objectStore) set(id Hash, data []byte) {
	_ = s.db.Set(ObjectKey(id), data)
}

// delete removes an object.
func (s *objectStore) delete(id Hash) {
	_ = s.db.Delete(ObjectKey(id))
}

// extractObjectID extracts the object ID from raw object bytes.
func extractObjectID(data []byte) Hash {
	obj := types.GetRootAsObject(data, 0)

	var id Hash
	if idBytes := obj.IdBytes(); len(idBytes) == 32 {
		copy(id[:], idBytes)
	}

	return id
}
