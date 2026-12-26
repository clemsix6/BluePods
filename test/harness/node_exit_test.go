package harness

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNodeExit_KeepsLastEvent stands a script in for the node binary: it leaves more
// output behind than its pipe can hold and exits at once, so its last lines are
// still unread when the process is gone. The journal must have them anyway.
func TestNodeExit_KeepsLastEvent(t *testing.T) {
	dir := t.TempDir()
	lines := strings.Repeat(`{"msg":"filler","event":"filler"}`+"\n", 1<<14) + `{"msg":"last","event":"last"}` + "\n"
	output := filepath.Join(dir, "output")
	script := filepath.Join(dir, "node.sh")

	if err := os.WriteFile(output, []byte(lines), 0o644); err != nil {
		t.Fatalf("write output: %v", err)
	}
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexec cat '"+output+"'\n"), 0o755); err != nil {
		t.Fatalf("write script: %v", err)
	}

	n, err := newNode(0, dir, script, "127.0.0.1:0")
	if err != nil {
		t.Fatalf("new node: %v", err)
	}
	if err := n.Start(NodeArgs{}); err != nil {
		t.Fatalf("start: %v", err)
	}

	select {
	case <-n.done:
	case <-time.After(time.Minute):
		n.Kill()
		t.Fatal("the script never finished")
	}

	if got := len(n.Journal().Events("last")); got != 1 {
		t.Fatalf("journal holds %d copies of the last event, want 1 (%d lines read)", got, len(n.Journal().all()))
	}
}
