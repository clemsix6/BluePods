package main

import (
	"testing"
	"time"

	"BluePods/internal/storage"
	"BluePods/internal/sync"
)

// TestSnapshot_OfALiveNodeIsAccepted checks a node that joins accepts the snapshot a
// node really serves, taken while it produces and commits: one built by hand for a test
// holds neither the vertices still waiting for their commit nor the genesis objects.
func TestSnapshot_OfALiveNodeIsAccepted(t *testing.T) {
	n := newFetchTestNode(t)
	n.cfg.Bootstrap, n.cfg.MinValidators = true, 1

	if err := n.initConsensus(); err != nil {
		t.Fatalf("start consensus: %v", err)
	}
	t.Cleanup(func() { n.dag.Close() })

	n.snapManager = sync.NewSnapshotManager(n.storage, n.dag)
	n.snapManager.SetDomainExporter(n.state)
	n.snapManager.Start()
	t.Cleanup(n.snapManager.Stop)

	var served []byte
	for deadline := time.Now().Add(20 * time.Second); served == nil; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no snapshot served")
		}

		served, _ = n.snapManager.Latest()
	}

	data, err := sync.DecompressSnapshot(served)
	if err != nil {
		t.Fatalf("decompress: %v", err)
	}

	db, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	snapshot, err := sync.ApplySnapshot(db, data)
	if err != nil {
		t.Fatalf("the snapshot of a live node is refused: %v", err)
	}

	if snapshot.ObjectsLength() == 0 || snapshot.VerticesLength() == 0 {
		t.Fatalf("%d objects and %d vertices: the node had nothing to serve", snapshot.ObjectsLength(), snapshot.VerticesLength())
	}
}
