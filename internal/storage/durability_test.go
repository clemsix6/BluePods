package storage

import (
	"bytes"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
)

// newStrictStorage opens a storage over a filesystem that forgets, on a power
// loss, everything it was not told to sync. The database directory exists and is
// synced beforehand, so only what happens inside it is under test.
func newStrictStorage(t *testing.T) (*Storage, *vfs.MemFS) {
	t.Helper()

	fs := vfs.NewStrictMem()
	if err := fs.MkdirAll("db", 0o755); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	root, err := fs.OpenDir("")
	if err != nil {
		t.Fatalf("open root: %v", err)
	}
	if err := root.Sync(); err != nil {
		t.Fatalf("sync root: %v", err)
	}
	root.Close()

	s, err := open("db", fs)
	if err != nil {
		t.Fatalf("open: %v", err)
	}

	return s, fs
}

// powerLoss simulates the machine losing power while s is open: everything the
// filesystem was not explicitly told to sync is gone. It returns the storage
// reopened over what survived.
func powerLoss(t *testing.T, s *Storage, fs *vfs.MemFS) *Storage {
	t.Helper()

	// Syncs are ignored from here on, so closing the abandoned instance cannot
	// save what the power loss is supposed to destroy.
	fs.SetIgnoreSyncs(true)
	if err := s.Close(); err != nil {
		t.Fatalf("close abandoned storage: %v", err)
	}
	fs.ResetToSyncedState()
	fs.SetIgnoreSyncs(false)

	reopened, err := open("db", fs)
	if err != nil {
		t.Fatalf("reopen after power loss: %v", err)
	}
	t.Cleanup(func() { reopened.Close() })

	return reopened
}

// TestSetBatchSyncSurvivesPowerLoss proves the durable batch is on disk the
// moment the call returns, together with every write issued before it.
func TestSetBatchSyncSurvivesPowerLoss(t *testing.T) {
	s, fs := newStrictStorage(t)

	if err := s.Set([]byte("earlier"), []byte("0")); err != nil {
		t.Fatalf("Set: %v", err)
	}

	pairs := []KeyValue{
		{Key: []byte("round"), Value: []byte("7")},
		{Key: []byte("vertex"), Value: []byte("bytes")},
	}
	if err := s.SetBatchSync(pairs); err != nil {
		t.Fatalf("SetBatchSync: %v", err)
	}

	reopened := powerLoss(t, s, fs)

	for _, kv := range append(pairs, KeyValue{Key: []byte("earlier"), Value: []byte("0")}) {
		got, err := reopened.Get(kv.Key)
		if err != nil {
			t.Fatalf("Get(%q): %v", kv.Key, err)
		}
		if !bytes.Equal(got, kv.Value) {
			t.Errorf("Get(%q) after power loss = %q, want %q", kv.Key, got, kv.Value)
		}
	}
}
