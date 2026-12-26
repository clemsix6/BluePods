package consensus

import (
	"bytes"

	"BluePods/internal/storage"
)

// committedTxPrefix is the storage key prefix for committed transaction hashes.
// It records every transaction already processed at commit, so one that reaches the
// commit path again, in another producer's vertex or because someone sent it again,
// executes exactly once. It is committed state like any other: two nodes that do not
// remember the same transactions reach different verdicts on the next replay, so the
// records travel in sync snapshots.
var committedTxPrefix = []byte("c:")

// prefixIterator is the read surface shared by the live ledger and a consistent
// storage snapshot.
type prefixIterator interface {
	// IteratePrefix visits every key-value pair with the given prefix.
	IteratePrefix(prefix []byte, fn func(key, value []byte) error) error
}

// CommittedTxRecord returns the storage record that marks a transaction processed.
func CommittedTxRecord(txHash Hash) storage.KeyValue {
	return storage.KeyValue{Key: append(bytes.Clone(committedTxPrefix), txHash[:]...), Value: []byte{1}}
}

// CommittedTxs returns the hash of every transaction src records as processed,
// concatenated in ascending order.
func CommittedTxs(src prefixIterator) ([]byte, error) {
	var hashes []byte

	err := src.IteratePrefix(committedTxPrefix, func(key, _ []byte) error {
		hashes = append(hashes, key[len(committedTxPrefix):]...)
		return nil
	})

	return hashes, err
}
