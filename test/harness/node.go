package harness

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// stopTimeout bounds how long Stop waits for a graceful exit before
// escalating to Kill.
const stopTimeout = 15 * time.Second

// ulimitBlock is the unit POSIX gives the shell's file size limit, in bytes.
const ulimitBlock = 512

// NodeArgs configures a node process launch. A node with no BootstrapAddr is the founder
// of the cluster's network file and starts from it; any other syncs from that address,
// verifying its join against TrustCheckpoint, or against the founder without one. The
// rest is cluster-wide tuning, unchanged across a node's restarts.
type NodeArgs struct {
	Network         string // Network is the path of the network file every node of the cluster is given
	BootstrapAddr   string // BootstrapAddr is the alive node this one syncs from and registers against (empty = the founder)
	SystemPod       string // SystemPod is the path to the system pod WASM
	SyncBuffer      int    // SyncBuffer is the sync buffer in seconds (0 = node default)
	GossipFanout    int    // GossipFanout is peers per vertex gossip (0 = node default)
	TrustCheckpoint string // TrustCheckpoint is the <epoch>:<validator-root hex> pair this node verifies its join against (empty = the founder judges)
	Listener        bool   // Listener starts a node that follows the network without registering or producing
}

// Node is one managed node process: its identity (data directory, key, QUIC
// address) is fixed at construction and survives Stop/Kill/Restart, so a
// restarted node resumes the same identity over the same data.
type Node struct {
	Index    int    // Index is the node's position in the cluster
	Dir      string // Dir is the node's data directory
	KeyPath  string // KeyPath is the Ed25519 key file
	QUICAddr string // QUICAddr is the node's listen address

	binaryPath string // binaryPath is the compiled node binary shared by every node

	mu        sync.Mutex    // mu guards every field below
	fileLimit int           // fileLimit caps the size of the files the next process writes, in bytes (0 = none)
	args      NodeArgs      // args is the last NodeArgs passed to Start, reused (role-adjusted) by Restart
	bootstrap bool          // bootstrap records whether THIS node is the cluster's bootstrap identity
	cmd       *exec.Cmd     // cmd is the current live process, nil before the first Start
	alive     bool          // alive is true between a successful Start and the process exiting
	exitErr   error         // exitErr is the last process exit error, if any
	done      chan struct{} // done closes when the current process (and its stdout pump) has fully exited
	stdoutLog *os.File      // stdoutLog is the open <Dir>/stdout.log handle
	stderrLog *os.File      // stderrLog is the open <Dir>/stderr.log handle

	journal *Journal // journal is this node's event journal, stable across restarts
}

// newNode creates a Node with a fixed identity under dir. It does not start a
// process; call Start to do that.
func newNode(index int, dir, binaryPath, quicAddr string) (*Node, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, fmt.Errorf("create node dir %s:\n%w", dir, err)
	}

	return &Node{
		Index:      index,
		Dir:        dir,
		KeyPath:    filepath.Join(dir, "key"),
		QUICAddr:   quicAddr,
		binaryPath: binaryPath,
		journal:    NewJournal(fmt.Sprintf("node-%d", index)),
	}, nil
}

// Start spawns the node process with args and wires the stdout pump into the
// journal. It stores args (role-adjusted by future Restart calls) and
// records whether this is the cluster's bootstrap identity.
func (n *Node) Start(args NodeArgs) error {
	n.mu.Lock()
	n.args = args
	n.bootstrap = args.BootstrapAddr == ""
	prevStdout, prevStderr := n.stdoutLog, n.stderrLog
	n.mu.Unlock()

	// A prior generation's log handles (from an earlier Start/Restart) are no
	// longer needed once its process and pump have fully quiesced, which is
	// guaranteed by the time Start is called again (Restart's caller always
	// stops or kills the previous generation first).
	if prevStdout != nil {
		prevStdout.Close()
	}
	if prevStderr != nil {
		prevStderr.Close()
	}

	stdoutLog, err := os.OpenFile(filepath.Join(n.Dir, "stdout.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("open stdout.log for node %d:\n%w", n.Index, err)
	}

	stderrLog, err := os.OpenFile(filepath.Join(n.Dir, "stderr.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		stdoutLog.Close()
		return fmt.Errorf("open stderr.log for node %d:\n%w", n.Index, err)
	}

	cmd := n.command(args)
	cmd.Stderr = stderrLog

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		stdoutLog.Close()
		stderrLog.Close()
		return fmt.Errorf("stdout pipe for node %d:\n%w", n.Index, err)
	}

	if err := cmd.Start(); err != nil {
		stdoutLog.Close()
		stderrLog.Close()
		return fmt.Errorf("start node %d:\n%w", n.Index, err)
	}

	done := make(chan struct{})

	n.mu.Lock()
	n.cmd = cmd
	n.alive = true
	n.exitErr = nil
	n.done = done
	n.stdoutLog = stdoutLog
	n.stderrLog = stderrLog
	n.mu.Unlock()

	var pumpDone sync.WaitGroup
	pumpDone.Add(1)

	go n.pumpStdout(stdout, &pumpDone)
	go n.awaitExit(cmd, done, &pumpDone)

	return nil
}

// LimitFiles makes the node's next start run with a cap on the size of every file it
// writes, in bytes: past it the kernel refuses the write, as a full disk would. Its
// event stream is a pipe and is not affected. Zero lifts the cap.
func (n *Node) LimitFiles(bytes int) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.fileLimit = bytes
}

// command builds the process to start. A file cap is a property a process inherits,
// so a shell sets it on itself and then becomes the node, keeping its PID.
func (n *Node) command(args NodeArgs) *exec.Cmd {
	n.mu.Lock()
	limit := n.fileLimit
	n.mu.Unlock()

	nodeArgs := n.buildArgs(args)
	if limit == 0 {
		return exec.Command(n.binaryPath, nodeArgs...)
	}

	blocks := strconv.Itoa(limit / ulimitBlock)
	shell := []string{"-c", `ulimit -f "$1" && shift && exec "$@"`, "sh", blocks, n.binaryPath}

	return exec.Command("sh", append(shell, nodeArgs...)...)
}

// buildArgs constructs the node's command-line arguments. The harness always
// runs nodes with --log-format=json, --test-hooks and --faucet: the journal
// requires the first, the invariant checker and partition scenarios the second,
// and every scenario funds its wallets through the last.
func (n *Node) buildArgs(args NodeArgs) []string {
	out := []string{
		"--network", args.Network,
		"--data", n.Dir,
		"--quic", n.QUICAddr,
		"--key", n.KeyPath,
		"--system-pod", args.SystemPod,
		"--log-format", "json",
		"--test-hooks",
		"--faucet",
	}

	if args.SyncBuffer > 0 {
		out = append(out, "--sync-buffer", strconv.Itoa(args.SyncBuffer))
	}
	if args.GossipFanout > 0 {
		out = append(out, "--gossip-fanout", strconv.Itoa(args.GossipFanout))
	}
	if args.BootstrapAddr != "" {
		out = append(out, "--bootstrap-addr", args.BootstrapAddr)
	}
	if args.TrustCheckpoint != "" {
		out = append(out, "--trust-checkpoint", args.TrustCheckpoint)
	}
	if args.Listener {
		out = append(out, "--listener")
	}

	return out
}

// SetTrustCheckpoint pins the checkpoint this node's NEXT start verifies its
// join against, replacing whatever it started with. The cluster sets it before
// restarting any node handed an upstream, because only the node's own data
// directory decides whether it will be needed: a restart over adopted state
// resumes and leaves it unused, while a directory holding nothing joins and is
// judged against it.
func (n *Node) SetTrustCheckpoint(checkpoint string) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.args.TrustCheckpoint = checkpoint
}

// pumpStdout reads complete lines from the process's stdout, appending every
// raw line (terminated or not) to stdout.log and feeding only newline-
// terminated lines to the journal. A final unterminated chunk after a hard
// kill is dropped from the journal by construction: it is never followed by
// a newline before the pipe closes. A journal parse error is recorded on the
// node, not treated as fatal at pump time.
func (n *Node) pumpStdout(r io.Reader, done *sync.WaitGroup) {
	defer done.Done()

	reader := bufio.NewReader(r)

	for {
		line, err := reader.ReadString('\n')

		if len(line) > 0 {
			n.mu.Lock()
			log := n.stdoutLog
			n.mu.Unlock()
			if log != nil {
				log.WriteString(line)
			}

			if strings.HasSuffix(line, "\n") {
				n.journal.Append([]byte(line)) //nolint:errcheck // stored on the node below
			}
		}

		if err != nil {
			return
		}
	}
}

// awaitExit waits for the stdout pump to drain and for the process to exit,
// then closes done so Stop/Kill/WaitEvent can observe the generation as
// fully finished. The pump comes first: Wait closes the pipe as soon as the
// process is gone, and would drop the lines still in it.
func (n *Node) awaitExit(cmd *exec.Cmd, done chan struct{}, pump *sync.WaitGroup) {
	pump.Wait()
	err := cmd.Wait()

	n.mu.Lock()
	n.alive = false
	n.exitErr = err
	n.mu.Unlock()

	close(done)
}

// Stop sends SIGTERM and waits for the process to exit, escalating to Kill
// if it does not exit within stopTimeout.
func (n *Node) Stop() error {
	n.mu.Lock()
	cmd := n.cmd
	done := n.done
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil || !n.Alive() {
		return nil
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		return fmt.Errorf("signal node %d:\n%w", n.Index, err)
	}

	select {
	case <-done:
		return nil
	case <-time.After(stopTimeout):
		n.Kill()
		return nil
	}
}

// Kill sends SIGKILL and waits for the process (and its stdout pump) to
// fully exit.
func (n *Node) Kill() {
	n.mu.Lock()
	cmd := n.cmd
	done := n.done
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return
	}

	cmd.Process.Kill()

	if done != nil {
		<-done
	}
}

// WaitExit waits for the process to end by itself and returns its exit code.
func (n *Node) WaitExit(ctx context.Context) (int, error) {
	n.mu.Lock()
	cmd, done := n.cmd, n.done
	n.mu.Unlock()

	if cmd == nil {
		return 0, fmt.Errorf("node %d never started", n.Index)
	}

	select {
	case <-done:
		return cmd.ProcessState.ExitCode(), nil
	case <-ctx.Done():
		return 0, fmt.Errorf("node %d still runs:\n%w", n.Index, ctx.Err())
	}
}

// Restart starts the same node again: same key, data directory and port,
// opening a new journal segment first. The founder restarts with no upstream;
// every other node restarts with --bootstrap-addr=syncFrom (an alive node, not
// necessarily the one it first synced from).
func (n *Node) Restart(syncFrom string) error {
	n.mu.Lock()
	args := n.args
	bootstrap := n.bootstrap
	n.mu.Unlock()

	args.BootstrapAddr = syncFrom
	if bootstrap {
		args.BootstrapAddr = ""
	}

	n.journal.NewSegment()

	return n.Start(args)
}

// isBootstrap reports whether this node is the cluster's bootstrap identity,
// the founder the others synced from. It restarts with no upstream.
func (n *Node) isBootstrap() bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.bootstrap
}

// trustCheckpointArg returns the checkpoint value this node last started (or
// restarted) with, guarded by n.mu like every other read of args: the pump
// and awaitExit goroutines never touch args, but SetTrustCheckpoint and
// Restart do, from the test goroutine, so an unguarded read races them under
// -race.
func (n *Node) trustCheckpointArg() string {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.args.TrustCheckpoint
}

// Alive reports whether the process is currently running.
func (n *Node) Alive() bool {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.alive
}

// Journal returns this node's event journal.
func (n *Node) Journal() *Journal {
	return n.journal
}

// ParseError returns the first schema-drift error seen on this node's stdout
// stream, if any.
func (n *Node) ParseError() error {
	return n.journal.ParseError()
}

// WaitEvent blocks until an event matching name and preds is recorded, ctx
// ends, or the process exits before the event ever arrives (in which case
// the error reports the exit cause instead of a plain timeout).
func (n *Node) WaitEvent(ctx context.Context, name string, preds ...Pred) (Event, error) {
	n.mu.Lock()
	done := n.done
	n.mu.Unlock()

	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	stop := make(chan struct{})
	defer close(stop)

	if done != nil {
		go func() {
			select {
			case <-done:
				cancel()
			case <-stop:
			}
		}()
	}

	e, err := n.journal.Wait(waitCtx, name, preds...)
	if err != nil && ctx.Err() == nil && !n.Alive() {
		n.mu.Lock()
		exitErr := n.exitErr
		n.mu.Unlock()

		return Event{}, fmt.Errorf("node %d exited before event %q (exit: %v), see %s",
			n.Index, name, exitErr, filepath.Join(n.Dir, "stderr.log"))
	}

	return e, err
}
