package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"testing"
	"time"

	"BluePods/internal/storage"
)

// scannedObjects is enough objects for the scan of an epoch change to still be
// running when the node closes.
const scannedObjects = 20_000

// TestClose_WaitsForTheEpochScan closes a node while the scan of its last epoch
// change is still reading the objects. A scan left behind reads a closed database,
// which takes the whole process down.
func TestClose_WaitsForTheEpochScan(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	trackObjects(t, dir, scannedObjects)

	n, _ := newFetchTestNodeAt(t, dir, key)
	n.cfg.Bootstrap, n.cfg.MinValidators, n.cfg.EpochLength = true, 1, 6
	if err := n.initConsensus(); err != nil {
		t.Fatalf("start the node: %v", err)
	}

	for deadline := time.Now().Add(30 * time.Second); n.dag.Epoch() == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the node never changed epoch")
		}
	}

	if err := n.Close(); err != nil {
		t.Fatalf("close the node: %v", err)
	}

	// What a scan left behind would hit, it hits now.
	time.Sleep(500 * time.Millisecond)
}

// trackObjects writes the tracking entries of count objects in a data directory.
func trackObjects(t *testing.T, dir string, count int) {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatal(err)
	}

	pairs := make([]storage.KeyValue, count)
	for i := range pairs {
		id := make([]byte, 32)
		binary.BigEndian.PutUint64(id, uint64(i)*0x9E3779B97F4A7C15)

		// Each has a parent of its own: version, replication and fees come first, then
		// the parent's kind and the parent.
		entry := make([]byte, 55)
		binary.BigEndian.PutUint64(entry[19:], uint64(i))

		pairs[i] = storage.KeyValue{Key: append([]byte("t:"), id...), Value: entry}
	}

	if err := db.SetBatch(pairs); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
}
