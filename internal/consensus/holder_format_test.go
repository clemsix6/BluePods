package consensus

import (
	"encoding/binary"
	"errors"
	"testing"

	"BluePods/internal/storage"
	"BluePods/internal/validators"
)

// frozenPair returns a frozen committee of two, one with a delegator behind it.
func frozenPair() *ValidatorSet {
	set := NewValidatorSet(nil)
	set.AddWithStake(Hash{0x51}, "127.0.0.1:9000", [48]byte{1}, 700, 300, false)
	set.SetDelegations(Hash{0x51}, []validators.Delegation{{Delegator: Hash{0xD1}, Amount: 300}})
	set.AddWithStake(Hash{0x52}, "127.0.0.1:9001", [48]byte{2}, 1000, 0, false)

	return set
}

// encodeWithoutDelegations writes a committee as nodes did before the positions behind
// each validator were frozen with it.
func encodeWithoutDelegations(set *ValidatorSet) []byte {
	buf := binary.BigEndian.AppendUint32(nil, uint32(set.Len()))
	for _, v := range set.All() {
		buf = appendValidatorRecord(buf, v)
	}

	return buf
}

// TestHolders_OnlyAWholeCommitteeIsRead checks a committee is read back whole or not at
// all: cut anywhere, followed by anything, or in the format without delegations.
func TestHolders_OnlyAWholeCommitteeIsRead(t *testing.T) {
	whole := encodeHolderSnapshot(frozenPair())

	got, err := decodeHolderSnapshot(whole)
	if err != nil || got.Len() != 2 || len(got.Get(Hash{0x51}).Delegations) != 1 {
		t.Fatalf("a whole committee was not read back: %v, %v", got, err)
	}

	for n := 1; n < len(whole); n++ {
		if _, err := decodeHolderSnapshot(whole[:n]); !errors.Is(err, errHolderRecord) {
			t.Fatalf("the first %d bytes of %d were accepted: %v", n, len(whole), err)
		}
	}
	if _, err := decodeHolderSnapshot(append(whole, 0)); !errors.Is(err, errHolderRecord) {
		t.Errorf("a trailing byte was accepted: %v", err)
	}
	if _, err := decodeHolderSnapshot(encodeWithoutDelegations(frozenPair())); !errors.Is(err, errHolderRecord) {
		t.Errorf("the format without delegations was accepted: %v", err)
	}
}

// openFormatNode opens a listener over db.
func openFormatNode(t *testing.T, db *storage.Storage, opts ...Option) *DAG {
	t.Helper()

	v := newTestValidator()
	opts = append([]Option{WithEpochLength(10), WithListenerMode(), WithDeferredStart()}, opts...)
	dag := New(db, NewValidatorSet(nil), nil, testSystemPod, 0, v.privKey, nil, opts...)
	t.Cleanup(dag.Close)

	return dag
}

// TestHolders_UnreadableStateIsNotLoaded checks a node says it cannot use a data
// directory or a snapshot as soon as one of its three committees is unreadable, and that
// a good snapshot replaces a bad directory.
func TestHolders_UnreadableStateIsNotLoaded(t *testing.T) {
	old := encodeWithoutDelegations(frozenPair())
	source := openFormatNode(t, newTestStorage(t))
	source.epochHolders, source.prevEpochHolders, source.nextEpochHolders = frozenPair(), frozenPair(), frozenPair()
	source.currentEpoch = 1
	good := source.encodeRegimeState()

	for _, key := range [][]byte{epochHoldersKey, prevEpochHoldersKey, nextEpochHoldersKey} {
		db := newTestStorage(t)
		if err := db.SetBatch(source.epochStateKVs()); err != nil {
			t.Fatal(err)
		}
		if err := openFormatNode(t, db).LoadError(); err != nil {
			t.Fatalf("setup: a good directory was refused: %v", err)
		}
		if err := db.Set(key, old); err != nil {
			t.Fatal(err)
		}

		if err := openFormatNode(t, db).LoadError(); !errors.Is(err, errHolderRecord) {
			t.Errorf("%s in the old format: load error %v", key, err)
		}
		if err := openFormatNode(t, db, WithSyncedRegimeState(good)).LoadError(); err != nil {
			t.Errorf("a good snapshot over a bad directory: load error %v", err)
		}
	}

	for n := 1; n < 17+3*(4+len(encodeHolderSnapshot(frozenPair()))); n++ {
		if err := new(DAG).applyRegimeState(good[:n]); !errors.Is(err, errHolderRecord) {
			t.Fatalf("a snapshot cut after %d bytes: load error %v", n, err)
		}
	}
}
