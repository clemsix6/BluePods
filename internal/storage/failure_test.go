package storage

import (
	"errors"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/cockroachdb/pebble/vfs/errorfs"
)

// diskFailureEnv names, in the process a failure test starts, the failure that
// process must run into.
const diskFailureEnv = "STORAGE_TEST_DISK_FAILURE"

// errDisk is what the simulated disk answers once it fails.
var errDisk = errors.New("simulated disk failure")

// diskFailure describes one way a disk can fail under a running node.
type diskFailure struct {
	kind   errorfs.OpKind   // kind is the operation the disk refuses
	suffix string           // suffix selects the files concerned
	use    func(s *Storage) // use makes the node touch the failing disk
}

// diskFailures lists the failures a node must not survive.
var diskFailures = map[string]diskFailure{
	"write to the log": {errorfs.OpKindWrite, ".log", func(s *Storage) {
		_ = s.Set([]byte("key"), []byte("value"))
	}},
	"round commit": {errorfs.OpKindWrite, ".log", func(s *Storage) {
		s.Ledger().Begin()
		_ = s.Ledger().Set([]byte("key"), []byte("value"))
		s.Ledger().Commit()
	}},
	"durable batch": {errorfs.OpKindWrite, ".log", func(s *Storage) {
		_ = s.SetBatchSync([]KeyValue{{Key: []byte("key"), Value: []byte("value")}})
	}},
	"background flush": {errorfs.OpKindWrite, ".sst", func(s *Storage) {
		_ = s.Set([]byte("key"), []byte("value"))
		_, _ = s.db.AsyncFlush()
	}},
	"read": {errorfs.OpKindRead, ".sst", func(s *Storage) {
		_, _ = s.Get([]byte("stored"))
	}},
	"read through the ledger": {errorfs.OpKindRead, ".sst", func(s *Storage) {
		s.Ledger().Begin()
		_, _ = s.Ledger().Get([]byte("stored"))
	}},
	"iteration": {errorfs.OpKindRead, ".sst", func(s *Storage) {
		_ = s.IteratePrefix(nil, func(_, _ []byte) error { return nil })
	}},
}

// TestFailingDiskStopsTheNode runs each failure in a process of its own, because
// stopping that process is the behavior under test. The process must end by
// itself, with an error status, saying what failed.
func TestFailingDiskStopsTheNode(t *testing.T) {
	if name := os.Getenv(diskFailureEnv); name != "" {
		surviveDiskFailure(t, diskFailures[name])
		return
	}

	for name := range diskFailures {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			cmd := exec.Command(os.Args[0], "-test.run=^TestFailingDiskStopsTheNode$")
			cmd.Env = append(os.Environ(), diskFailureEnv+"="+name)
			output, err := cmd.CombinedOutput()

			var exit *exec.ExitError
			if !errors.As(err, &exit) || strings.Contains(string(output), "still running") {
				t.Fatalf("the node survived a failing disk (%v):\n%s", err, output)
			}
			for _, want := range []string{"storage failed, stopping the node", errDisk.Error(), "event=node.stopping reason=storage_failed"} {
				if !strings.Contains(string(output), want) {
					t.Errorf("the node stopped without saying %q:\n%s", want, output)
				}
			}
		})
	}
}

// surviveDiskFailure opens a storage on a healthy disk, breaks the disk, uses
// it, and leaves the process time to notice. Returning is the failure.
func surviveDiskFailure(t *testing.T, failure diskFailure) {
	var broken atomic.Bool
	disk := errorfs.Wrap(vfs.NewMem(), errorfs.InjectorFunc(func(op errorfs.Op, path string) error {
		if broken.Load() && op.OpKind() == failure.kind && strings.HasSuffix(path, failure.suffix) {
			return errDisk
		}
		return nil
	}))

	s, err := open("db", disk)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	_ = s.Set([]byte("stored"), []byte("value"))
	if err := s.db.Flush(); err != nil {
		t.Fatalf("flush: %v", err)
	}

	broken.Store(true)
	failure.use(s)
	time.Sleep(10 * defaultSyncInterval)
	t.Fatal("still running")
}
