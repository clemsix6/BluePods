package harness

import (
	"fmt"
	"syscall"
	"time"
)

// Freeze suspends the node's process for d, then lets it go on. The node loses nothing and
// is told nothing: to the others it is a validator whose connection dropped for a while.
func (n *Node) Freeze(d time.Duration) error {
	n.mu.Lock()
	cmd := n.cmd
	n.mu.Unlock()

	if cmd == nil || cmd.Process == nil {
		return fmt.Errorf("node %d is not running", n.Index)
	}

	if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
		return fmt.Errorf("suspend node %d:\n%w", n.Index, err)
	}

	time.Sleep(d)

	if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
		return fmt.Errorf("resume node %d:\n%w", n.Index, err)
	}

	return nil
}
