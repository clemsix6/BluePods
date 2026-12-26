package sync

import (
	"bytes"
	"encoding/binary"
	"sort"

	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// coinContentSize is the content length of a coin: one little-endian balance.
const coinContentSize = 8

// singletonEntry holds a singleton (replication == 0) object's ID and full
// serialized bytes, collected for fingerprint hashing.
type singletonEntry struct {
	id   [32]byte
	data []byte
}

// StoredObject confronts an object's locally stored body with what the tracker
// says about it. Two holders of one object at one version must report the same
// Digest, and on any single node the body must agree with the tracker.
type StoredObject struct {
	ID             [32]byte // ID is the object identifier
	Replication    uint16   // Replication is the tracked holder count (0 = singleton)
	Version        uint64   // Version is the version written in the stored body
	TrackedVersion uint64   // TrackedVersion is the version the tracker holds
	OwnerTracked   bool     // OwnerTracked reports whether the body's owner is the tracker's parent reference
	Digest         [32]byte // Digest is BLAKE3 over the stored body
}

// collectTrackedObjects scans the cut's storage snapshot once and returns, both sorted
// by ID, the full bytes of every singleton (what the checksum hashes) and a
// description of every stored object the tracker knows.
func collectTrackedObjects(snap *storage.Snapshot, entries []consensus.ObjectTrackerEntry) ([]singletonEntry, []StoredObject) {
	tracked := make(map[[32]byte]consensus.ObjectTrackerEntry, len(entries))
	for _, e := range entries {
		tracked[e.ID] = e
	}

	var singletons []singletonEntry
	var objects []StoredObject

	_ = snap.Iterate(func(key, value []byte) error {
		if len(key) != objectKeySize || isConsensusKey(key) {
			return nil
		}

		entry, ok := tracked[[32]byte(key)]
		if !ok {
			return nil
		}

		data := append([]byte(nil), value...)
		objects = append(objects, describeStored(entry, data))

		if entry.Replication == 0 {
			singletons = append(singletons, singletonEntry{id: entry.ID, data: data})
		}

		return nil
	})

	sort.Slice(singletons, func(i, j int) bool { return bytes.Compare(singletons[i].id[:], singletons[j].id[:]) < 0 })
	sort.Slice(objects, func(i, j int) bool { return bytes.Compare(objects[i].ID[:], objects[j].ID[:]) < 0 })

	return singletons, objects
}

// describeStored builds the StoredObject confronting a stored body with its
// tracker entry.
func describeStored(entry consensus.ObjectTrackerEntry, data []byte) StoredObject {
	body := types.GetRootAsObject(data, 0)

	return StoredObject{
		ID:             entry.ID,
		Replication:    entry.Replication,
		Version:        body.Version(),
		TrackedVersion: entry.Version,
		OwnerTracked:   bytes.Equal(body.OwnerBytes(), entry.Parent[:]),
		Digest:         blake3.Sum256(data),
	}
}

// sumCoinBalances adds up the balances stored in coin objects. A coin is
// recognized by its content being exactly one balance, the only shape the
// system pod gives a singleton of that size.
func sumCoinBalances(singletons []singletonEntry) uint64 {
	var total uint64

	for _, s := range singletons {
		content := types.GetRootAsObject(s.data, 0).ContentBytes()
		if len(content) == coinContentSize {
			total += binary.LittleEndian.Uint64(content)
		}
	}

	return total
}
