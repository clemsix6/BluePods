package storage

import (
	"bytes"
	"errors"
	"sync"
	"time"

	"github.com/cockroachdb/pebble"
	"github.com/cockroachdb/pebble/vfs"
)

const (
	// defaultSyncInterval is the default interval between WAL syncs.
	defaultSyncInterval = 100 * time.Millisecond
)

// KeyValue represents a key-value pair for batch operations.
type KeyValue struct {
	Key   []byte // Key is the key to store
	Value []byte // Value is the value to store
}

// Storage provides a simple key-value store backed by Pebble.
// Writes are non-blocking (NoSync) and a background goroutine
// periodically syncs the WAL to disk for durability.
//
// A failing disk stops the node (see stopOnFailure), whether a read or a write
// hit it: no caller ever has to decide what a storage error means, so the errors
// its methods return are always nil, except the ones a caller's own iteration
// function returns.
type Storage struct {
	db       *pebble.DB    // db is the underlying Pebble database
	ledger   *Ledger       // ledger is the part of the storage written one round at a time
	stopSync chan struct{} // stopSync signals the sync goroutine to stop
	wg       sync.WaitGroup
}

// New creates a new Storage instance at the given path.
// It starts a background goroutine that syncs the WAL periodically.
func New(path string) (*Storage, error) {
	return open(path, vfs.Default)
}

// open creates a Storage over the given filesystem, so tests can run it on one
// that simulates a power loss or a failing disk.
func open(path string, fs vfs.FS) (*Storage, error) {
	opts := &pebble.Options{
		FS:                          fs,
		Cache:                       pebble.NewCache(32 << 20), // 32 MB cache
		MemTableSize:                16 << 20,                  // 16 MB memtable
		MemTableStopWritesThreshold: 2,
		Logger:                      pebbleLogger{},
		EventListener:               stopOnBackgroundFailures(),
	}

	db, err := pebble.Open(path, opts)
	if err != nil {
		return nil, err
	}

	s := &Storage{
		db:       db,
		ledger:   &Ledger{db: db},
		stopSync: make(chan struct{}),
	}

	s.startSyncLoop()

	return s, nil
}

// Ledger returns the part of the storage written one round at a time. Every
// caller gets the same one, so all of a round's writes land together.
func (s *Storage) Ledger() *Ledger {
	return s.ledger
}

// Get retrieves the value for the given key.
// Returns nil if the key does not exist.
func (s *Storage) Get(key []byte) ([]byte, error) {
	return getFrom(s.db, key), nil
}

// Set stores a key-value pair.
// The write is buffered and synced periodically by the background goroutine.
func (s *Storage) Set(key, value []byte) error {
	stopOnFailure("write", s.db.Set(key, value, pebble.NoSync))

	return nil
}

// Delete removes a key from the store.
// The write is buffered and synced periodically by the background goroutine.
func (s *Storage) Delete(key []byte) error {
	stopOnFailure("delete", s.db.Delete(key, pebble.NoSync))

	return nil
}

// SetBatch atomically stores multiple key-value pairs.
// Either all pairs are written or none.
// The write is buffered and synced periodically by the background goroutine.
func (s *Storage) SetBatch(pairs []KeyValue) error {
	writeBatch(s.db, pairs, pebble.NoSync)

	return nil
}

// SetBatchSync atomically stores multiple key-value pairs and returns only once
// they are on disk, along with every write issued before them. It costs a disk
// sync, so it is reserved for what must survive a crash before the node acts on
// it, such as a signed message about to be broadcast.
func (s *Storage) SetBatchSync(pairs []KeyValue) error {
	writeBatch(s.db, pairs, pebble.Sync)

	return nil
}

// Replace drops everything the storage holds and stores the given pairs instead,
// in one atomic write: a crash leaves either the old content or the new one. The
// caller must be the only one writing.
func (s *Storage) Replace(pairs []KeyValue) error {
	batch := s.db.NewBatch()
	if last := s.lastKey(); last != nil {
		stopOnFailure("replace", batch.DeleteRange(nil, append(last, 0), nil))
	}
	addTo(batch, pairs)

	stopOnFailure("replace", batch.Commit(pebble.NoSync))
	stopOnFailure("replace", batch.Close())

	return nil
}

// Empty reports whether the storage holds nothing at all.
func (s *Storage) Empty() bool {
	return s.lastKey() == nil
}

// lastKey returns the greatest key stored, or nil when there is none.
func (s *Storage) lastKey() []byte {
	iter, err := s.db.NewIter(nil)
	stopOnFailure("iteration", err)

	var last []byte
	if iter.Last() {
		last = bytes.Clone(iter.Key())
	}
	stopOnFailure("iteration", iter.Close())

	return last
}

// IteratePrefix calls fn for each key-value pair with the given prefix, in key
// order. An empty prefix visits everything. If fn returns an error, iteration
// stops and the error is returned.
func (s *Storage) IteratePrefix(prefix []byte, fn func(key, value []byte) error) error {
	return iterate(s.db, prefix, prefixUpperBound(prefix), fn)
}

// Snapshot is a consistent read-only view of the database at the instant it was
// created. Reads and iterations observe exactly the keys present then, unaffected
// by later writes, so a caller can capture a cut under a lock and release the lock
// before the (possibly long) scan. Close releases the underlying resources.
type Snapshot struct {
	snap *pebble.Snapshot // snap is the underlying Pebble snapshot
}

// Snapshot returns a consistent read-only view of the database at the moment of
// the call. The caller MUST Close it to release the pinned sstables.
func (s *Storage) Snapshot() *Snapshot {
	return &Snapshot{snap: s.db.NewSnapshot()}
}

// IteratePrefix calls fn for each key-value pair in the snapshot with the given
// prefix, in key order. If fn returns an error, iteration stops and the error is
// returned.
func (s *Snapshot) IteratePrefix(prefix []byte, fn func(key, value []byte) error) error {
	return iterate(s.snap, prefix, prefixUpperBound(prefix), fn)
}

// Close releases the snapshot's pinned resources.
func (s *Snapshot) Close() error {
	return s.snap.Close()
}

// getFrom reads a copy of the value stored under key, or nil when there is none.
func getFrom(r pebble.Reader, key []byte) []byte {
	value, closer, err := r.Get(key)
	if errors.Is(err, pebble.ErrNotFound) {
		return nil
	}
	stopOnFailure("read", err)

	// Copy the value since it's invalid after closer.Close()
	result := make([]byte, len(value))
	copy(result, value)
	stopOnFailure("read", closer.Close())

	return result
}

// writeBatch commits pairs as one atomic batch under the given durability.
func writeBatch(db *pebble.DB, pairs []KeyValue, opts *pebble.WriteOptions) {
	batch := db.NewBatch()
	addTo(batch, pairs)

	stopOnFailure("batch write", batch.Commit(opts))
	stopOnFailure("batch write", batch.Close())
}

// addTo stages pairs in batch.
func addTo(batch *pebble.Batch, pairs []KeyValue) {
	for _, kv := range pairs {
		stopOnFailure("batch write", batch.Set(kv.Key, kv.Value, nil))
	}
}

// iterate calls fn for each pair of r between two keys, lower included and upper
// excluded, in key order. It stops at the first error fn returns, and returns it.
func iterate(r pebble.Reader, lower, upper []byte, fn func(key, value []byte) error) error {
	iter, err := r.NewIter(&pebble.IterOptions{LowerBound: lower, UpperBound: upper})
	stopOnFailure("iteration", err)

	for iter.First(); iter.Valid(); iter.Next() {
		value, err := iter.ValueAndErr()
		stopOnFailure("iteration", err)

		if err := fn(iter.Key(), value); err != nil {
			stopOnFailure("iteration", iter.Close())
			return err
		}
	}

	stopOnFailure("iteration", iter.Close())

	return nil
}

// prefixUpperBound computes the exclusive upper bound for a prefix scan.
// Increments the last byte; returns nil (unbounded) if prefix is empty or all 0xFF.
func prefixUpperBound(prefix []byte) []byte {
	upper := make([]byte, len(prefix))
	copy(upper, prefix)

	for i := len(upper) - 1; i >= 0; i-- {
		upper[i]++
		if upper[i] != 0 {
			return upper
		}
	}

	return nil // all 0xFF → unbounded
}

// Close stops the sync goroutine and closes the database. It performs a final
// sync before closing to ensure durability.
//
// A round still open is dropped, as a crash would drop it, provided whoever writes it
// has stopped: what a loop still running writes after that belongs to no round, and
// can reach the disk.
func (s *Storage) Close() error {
	close(s.stopSync)
	s.wg.Wait()

	s.ledger.discard()
	s.sync()

	return s.db.Close()
}

// startSyncLoop starts the background goroutine that periodically syncs the WAL.
func (s *Storage) startSyncLoop() {
	s.wg.Add(1)

	go func() {
		defer s.wg.Done()

		ticker := time.NewTicker(defaultSyncInterval)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				s.sync()
			case <-s.stopSync:
				return
			}
		}
	}()
}

// sync forces a WAL sync to disk.
func (s *Storage) sync() {
	stopOnFailure("disk sync", s.db.LogData(nil, pebble.Sync))
}
