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
// refuses it for its date alone, so the whole epoch is forgotten at once.
//
// The records are committed state like any other: two nodes that do not remember the
// same transactions reach different verdicts on the next replay, so they travel in
// sync snapshots.
var committedTxPrefix = []byte("c:")

// committedTxSize is the size of a record's key past its prefix: an epoch and a hash.
const committedTxSize = 8 + 32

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

// CommittedTxs returns the transactions src records as processed, as one string of
// fixed-size entries in key order.
func CommittedTxs(src prefixIterator) ([]byte, error) {
	var entries []byte

	err := src.IteratePrefix(committedTxPrefix, func(key, _ []byte) error {
		entries = append(entries, key[len(committedTxPrefix):]...)
		return nil
	})

	return entries, err
}

// CommittedTxRecords turns what CommittedTxs returned back into storage records.
func CommittedTxRecords(entries []byte) ([]storage.KeyValue, error) {
	if len(entries)%committedTxSize != 0 {
		return nil, fmt.Errorf("committed transactions: %d bytes is not a whole number of entries", len(entries))
	}

	records := make([]storage.KeyValue, 0, len(entries)/committedTxSize)
	for entry := range slices.Chunk(entries, committedTxSize) {
		records = append(records, storage.KeyValue{Key: append(bytes.Clone(committedTxPrefix), entry...), Value: []byte{1}})
	}

	return records, nil
}

// wasCommitted reports whether a transaction has already been processed at commit.
func (ot *objectTracker) wasCommitted(validUntil uint64, txHash Hash) bool {
	value, err := ot.db.Get(committedTxKey(validUntil, txHash))

	return err == nil && value != nil
}

// markCommitted records a transaction as processed at commit.
func (ot *objectTracker) markCommitted(validUntil uint64, txHash Hash) {
	_ = ot.db.Set(committedTxKey(validUntil, txHash), []byte{1})
}

// forgetCommitted drops the processed transactions that could commit until the given
// epoch. It is only safe once no round of that epoch is left to commit.
func (ot *objectTracker) forgetCommitted(epoch uint64) {
	var keys [][]byte

	_ = ot.db.IteratePrefix(committedEpochPrefix(epoch), func(key, _ []byte) error {
		keys = append(keys, bytes.Clone(key))
		return nil
	})

	for _, key := range keys {
		_ = ot.db.Delete(key)
	}
}

// lifetimeRefusal returns why a transaction may not commit at the given round because
// of its last epoch, or nothing when it may. The epoch is the round's own, never the
// one this node believes it is in, so every node answers alike. A date too far ahead is
// refused too: it is what bounds how long a processed transaction is remembered.
func (d *DAG) lifetimeRefusal(tx *types.Transaction, commitRound uint64) string {
	epoch, validUntil := d.commitEpochForRound(commitRound), tx.ValidUntil()

	switch {
	case validUntil < epoch:
		return "expired"
	case validUntil-epoch > genesis.MaxTxLifetime:
		return "valid_until_too_far"
	default:
		return ""
	}
}
