package harness

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
)

// buildState holds the result of the one-time node binary build, shared by
// every cluster in a test run.
var buildState struct {
	once sync.Once
	path string
	err  error
}

// binaryPrefix starts the name of every node binary the harness builds; the PID of
// the test process that built it follows.
const binaryPrefix = "node-bin-"

// nodeBinary compiles cmd/node exactly once per test process, into a stable
// path under os.TempDir(), and returns it. Every cluster started in the same
// run reuses the same binary.
func nodeBinary() (string, error) {
	buildState.once.Do(func() {
		root, err := projectRoot()
		if err != nil {
			buildState.err = err
			return
		}

		dir := filepath.Join(os.TempDir(), "bluepods-harness")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			buildState.err = fmt.Errorf("create harness build dir %s:\n%w", dir, err)
			return
		}

		sweepBinaries(dir)

		path := binaryPath(dir, os.Getpid())

		cmd := exec.Command("go", "build", "-o", path, "./cmd/node")
		cmd.Dir = root

		if out, err := cmd.CombinedOutput(); err != nil {
			buildState.err = fmt.Errorf("build cmd/node:\n%s\n%w", out, err)
			return
		}

		buildState.path = path
	})

	return buildState.path, buildState.err
}

// binaryPath names the node binary built by the test process pid. The PID keeps
// concurrent test binaries' builds from sharing one output path: without it, one
// process executing the binary while another is mid-write (or has built a different
// revision) races on the same file.
func binaryPath(dir string, pid int) string {
	return filepath.Join(dir, binaryPrefix+strconv.Itoa(pid))
}

// sweepBinaries removes the node binaries whose test process is gone. A test process
// cannot be trusted to remove its own: a timeout or a kill leaves it no chance to.
// Removal is best effort, a leftover only costs space.
func sweepBinaries(dir string) {
	paths, _ := filepath.Glob(filepath.Join(dir, binaryPrefix+"*"))

	for _, path := range paths {
		pid, err := strconv.Atoi(strings.TrimPrefix(filepath.Base(path), binaryPrefix))
		if err == nil && errors.Is(syscall.Kill(pid, 0), syscall.ESRCH) {
			os.Remove(path)
		}
	}
}

// projectRoot walks up from the working directory to the module root, marked
// by go.mod.
func projectRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", fmt.Errorf("getwd:\n%w", err)
	}

	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}

		parent := filepath.Dir(dir)
		if parent == dir {
			return "", fmt.Errorf("could not find go.mod above %s", dir)
		}

		dir = parent
	}
}

// systemPodPath returns the path to the system pod WASM built at the module
// root, the same artifact every real-process test and scenario uses.
func systemPodPath() (string, error) {
	root, err := projectRoot()
	if err != nil {
		return "", err
	}

	path := filepath.Join(root, "pods", "pod-system", "build", "pod.wasm")
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("system pod not built at %s (run: cd pods/pod-system && make release):\n%w", path, err)
	}

	return path, nil
}
