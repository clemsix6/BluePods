package consensus

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"slices"

	"BluePods/internal/genesis"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// committedTxPrefix is the storage key prefix of the transactions already processed.
// They are remembered so one that reaches the commit path again, in another producer's
// vertex or because someone sent it again, executes exactly once. Each is filed under
// the last epoch it may commit in, then its hash: once that epoch is over every node
// refuses it for its date alone. The whole epoch is forgotten at once, an epoch later,
// which leaves the time to prove what became of each. The value is its txStatus.
//
// The records are committed state like any other: two nodes that do not remember the
// same transactions reach different verdicts on the next replay, so they travel in
// sync snapshots.
var committedTxPrefix = []byte("c:")

const (
	// committedTxKeySize is the size of a record's key past its prefix: an epoch and
	// a hash.
	committedTxKeySize = 8 + 32

	// committedTxSize is the size of a record in a snapshot: its key past the prefix,
	// then its status.
	committedTxSize = committedTxKeySize + 1
)

// prefixIterator is the read surface shared by the live ledger and a consistent
// storage snapshot.
type prefixIterator interface {
	// IteratePrefix visits every key-value pair with the given prefix.
	IteratePrefix(prefix []byte, fn func(key, value []byte) error) error
}

// committedTxKey returns the storage key that marks a transaction processed.
func committedTxKey(validUntil uint64, txHash Hash) []byte {
	return append(committedEpochPrefix(validUntil), txHash[:]...)
}

// committedEpochPrefix returns the key prefix of the processed transactions that may
// commit until the given epoch.
func committedEpochPrefix(validUntil uint64) []byte {
	return binary.BigEndian.AppendUint64(bytes.Clone(committedTxPrefix), validUntil)
}

// CommittedTxs returns the transactions src records as processed and their statuses,
// as one string of fixed-size entries in key order.
func CommittedTxs(src prefixIterator) ([]byte, error) {
	var entries []byte

	err := src.IteratePrefix(committedTxPrefix, func(key, value []byte) error {
		entries = append(append(entries, key[len(committedTxPrefix):]...), value...)
		return nil
	})

	return entries, err
}

// CommittedTxRecords turns what CommittedTxs returned back into storage records. One
// entry whose last byte is not a status refuses them all.
func CommittedTxRecords(entries []byte) ([]storage.KeyValue, error) {
	if len(entries)%committedTxSize != 0 {
		return nil, fmt.Errorf("committed transactions: %d bytes is not a whole number of entries", len(entries))
	}

	records := make([]storage.KeyValue, 0, len(entries)/committedTxSize)
	for entry := range slices.Chunk(entries, committedTxSize) {
		key, status := entry[:committedTxKeySize], entry[committedTxKeySize:]
		if !txStatus(status[0]).valid() {
			return nil, fmt.Errorf("committed transaction %x: %d is not a status", key, status[0])
		}

		records = append(records, storage.KeyValue{Key: append(bytes.Clone(committedTxPrefix), key...), Value: status})
	}

	return records, nil
}

// wasCommitted reports whether a transaction has already been processed at commit.
func (ot *objectTracker) wasCommitted(validUntil uint64, txHash Hash) bool {
	value, err := ot.db.Get(committedTxKey(validUntil, txHash))

	return err == nil && value != nil
}

// markCommitted records a transaction as processed at commit. It stands refused until
// a later step of the same round says otherwise.
func (ot *objectTracker) markCommitted(validUntil uint64, txHash Hash) {
	ot.setStatus(validUntil, txHash, statusRefused)
}

// forgetCommitted drops the processed transactions that could commit until the given
// epoch, with their statuses. It is only safe once no round of that epoch is left to
// commit.
func (ot *objectTracker) forgetCommitted(epoch uint64) {
	_ = ot.db.DeletePrefix(committedEpochPrefix(epoch))
}

// lifetimeRefusal returns why a transaction may not commit at the given round because
// of its last epoch, or FailNone when it may. The epoch is the round's own, never the
// one this node believes it is in, so every node answers alike. A date too far ahead is
// refused too: it is what bounds how long a processed transaction is remembered.
func (d *DAG) lifetimeRefusal(tx *types.Transaction, commitRound uint64) FailReason {
	epoch, validUntil := d.commitEpochForRound(commitRound), tx.ValidUntil()

	switch {
	case validUntil < epoch:
		return FailExpired
	case validUntil-epoch > genesis.MaxTxLifetime:
		return FailTooFar
	default:
		return FailNone
	}
}
