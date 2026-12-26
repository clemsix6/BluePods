package harness

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestSweepBinaries asserts the binary of a finished test process is removed, while
// the binary of a live one and any file the harness did not name are kept.
func TestSweepBinaries(t *testing.T) {
	finished := exec.Command("true")
	if err := finished.Run(); err != nil {
		t.Fatalf("run a process to completion: %v", err)
	}

	dir := t.TempDir()
	stale := binaryPath(dir, finished.Process.Pid)
	live := binaryPath(dir, os.Getpid())
	foreign := filepath.Join(dir, "notes")

	for _, path := range []string{stale, live, foreign} {
		if err := os.WriteFile(path, nil, 0o755); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}

	sweepBinaries(dir)

	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Errorf("the binary of a finished process is still there (stat: %v)", err)
	}
	for _, path := range []string{live, foreign} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was removed: %v", path, err)
		}
	}
}
