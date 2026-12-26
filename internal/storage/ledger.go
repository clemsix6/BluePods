package storage

import (
	"bytes"
	"errors"
	"sync"

	"github.com/cockroachdb/pebble"
)

// scanChunk is how many pairs a scan of the ledger reads each time it takes the
// lock. It trades the cost of taking it again for the time a writer waits.
const scanChunk = 1024

// errChunkFull stops an iteration that has read a whole chunk.
var errChunkFull = errors.New("chunk full")

// Ledger is the part of the storage that holds what rounds produce: objects and
// their versions, counters, validators, and the cursor saying how far the node
// got. Everything written between Begin and Commit reaches the disk as one
// atomic write, so a node killed at any moment restarts from the exact state of
// a complete round.
//
// Reads through the ledger see the open round's writes. Reads through Storage,
// and snapshots, only see complete rounds. When no round is open, writes go
// straight to the storage, which is what genesis and a snapshot import need.
//
// What no round produces, such as a vertex received from a peer, is written
// through Storage: it must not wait for a round, nor be lost with one.
type Ledger struct {
	db    *pebble.DB    // db is the underlying Pebble database
	mu    sync.RWMutex  // mu guards round, which Pebble does not protect from concurrent use
	round *pebble.Batch // round holds the open round's writes, nil between rounds
}

// store is what a ledger reads and writes: the open round when there is one, the
// database otherwise.
type store interface {
	pebble.Reader
	pebble.Writer
}

// Begin opens a round. A round belongs to a single goroutine, which must close it
// with Commit; opening a second one is a programming error.
func (l *Ledger) Begin() {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.round != nil {
		panic("storage: a round is already open")
	}

	l.round = l.db.NewIndexedBatch()
}

// Commit writes the whole round at once and closes it. It does not wait for the
// disk: a crash can lose the last rounds, never part of one.
func (l *Ledger) Commit() {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.round == nil {
		panic("storage: no round is open")
	}

	stopOnFailure("round commit", l.round.Commit(pebble.NoSync))
	stopOnFailure("round commit", l.round.Close())
	l.round = nil
}

// Get retrieves the value for the given key, or nil when it does not exist.
func (l *Ledger) Get(key []byte) ([]byte, error) {
	l.mu.RLock()
	defer l.mu.RUnlock()

	return getFrom(l.current(), key), nil
}

// Set stores a key-value pair.
func (l *Ledger) Set(key, value []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	stopOnFailure("write", l.current().Set(key, value, pebble.NoSync))

	return nil
}

// Delete removes a key.
func (l *Ledger) Delete(key []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	stopOnFailure("delete", l.current().Delete(key, pebble.NoSync))

	return nil
}

// DeletePrefix removes every key that starts with prefix, which must not be empty. It
// is one write however many keys there are, and reads none of them.
func (l *Ledger) DeletePrefix(prefix []byte) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	stopOnFailure("delete", l.current().DeleteRange(prefix, prefixUpperBound(prefix), pebble.NoSync))

	return nil
}

// SetBatch stores several pairs, all or none.
func (l *Ledger) SetBatch(pairs []KeyValue) error {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.round != nil {
		addTo(l.round, pairs)
		return nil
	}

	writeBatch(l.db, pairs, pebble.NoSync)

	return nil
}

// IteratePrefix calls fn for each pair whose key has the given prefix, in key
// order. It stops at the first error fn returns, and returns it.
//
// It holds the lock for one chunk of pairs at a time, never while fn runs, so a
// scan of every object does not hold back the round being committed. A scan that
// runs beside a round therefore sees each pair as it is when the scan gets there.
func (l *Ledger) IteratePrefix(prefix []byte, fn func(key, value []byte) error) error {
	from := prefix

	for {
		chunk := l.readChunk(from, prefixUpperBound(prefix))

		for _, pair := range chunk {
			if err := fn(pair.Key, pair.Value); err != nil {
				return err
			}
		}

		if len(chunk) < scanChunk {
			return nil
		}

		// The smallest key after the last one read.
		from = append(bytes.Clone(chunk[len(chunk)-1].Key), 0)
	}
}

// readChunk copies the first pairs between two keys, at most scanChunk of them.
func (l *Ledger) readChunk(lower, upper []byte) []KeyValue {
	l.mu.RLock()
	defer l.mu.RUnlock()

	var chunk []KeyValue

	_ = iterate(l.current(), lower, upper, func(key, value []byte) error {
		chunk = append(chunk, KeyValue{Key: bytes.Clone(key), Value: bytes.Clone(value)})
		if len(chunk) == scanChunk {
			return errChunkFull
		}

		return nil
	})

	return chunk
}

// current returns what reads and writes go to. The caller must hold mu.
func (l *Ledger) current() store {
	if l.round != nil {
		return l.round
	}

	return l.db
}

// discard drops the open round, if any, leaving the last complete one on disk.
func (l *Ledger) discard() {
	l.mu.Lock()
	defer l.mu.Unlock()

	if l.round == nil {
		return
	}

	stopOnFailure("round discard", l.round.Close())
	l.round = nil
}
