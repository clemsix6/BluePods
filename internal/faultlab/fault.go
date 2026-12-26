// Package faultlab injects deliberate faults into a node, to measure what the test
// harness detects. It must never reach the main branch.
package faultlab

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

var (
	name  = os.Getenv("BP_FAULT")
	node  = os.Getenv("BP_FAULT_NODE")
	after = envUint("BP_FAULT_ROUND")
	logTo = os.Getenv("BP_FAULT_LOG")
	fired atomic.Int64
	round atomic.Uint64
	mine  = isMine()
)

func envUint(k string) uint64 { v, _ := strconv.ParseUint(os.Getenv(k), 10, 64); return v }

func isMine() bool {
	if node == "all" || node == "any" {
		return true
	}
	return strings.Contains(strings.Join(os.Args, " ")+" ", "/node-"+node+"/")
}

// SetRound records the commit cursor, so faults arm only past a given round.
func SetRound(r uint64) {
	if round.Swap(r) != r && r%25 == 0 && logTo != "" && strings.Contains(strings.Join(os.Args, " "), "/node-2/") {
		Log("cursor", time.Now().Format("15:04:05"))
	}
}

// On reports whether fault f is active on this node, past the arming round.
func On(f string) bool { return name == f && mine && round.Load() >= after }

// Once is On, but true a single time per process.
func Once(f, detail string) bool {
	if !On(f) || !fired.CompareAndSwap(0, 1) {
		return false
	}
	if node == "any" && !claim() {
		return false
	}
	Log(f, detail)
	return true
}

// claim reports whether this node is the first of the cluster to reach the fault.
func claim() bool {
	fh, err := os.OpenFile(logTo+".claimed", os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return false
	}
	fh.Close()

	return true
}

// Log leaves a trace that the fault really happened.
func Log(f, detail string) {
	fh, err := os.OpenFile(logTo, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer fh.Close()
	fmt.Fprintf(fh, "fault=%s pid=%d round=%d %s\n", f, os.Getpid(), round.Load(), detail)
}
