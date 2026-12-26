package storage

import (
	"fmt"
	"os"

	"github.com/cockroachdb/pebble"

	"BluePods/internal/events"
	"BluePods/internal/logger"
)

// reasonStorageFailed is the reason a node gives when its own disk stops it.
const reasonStorageFailed = "storage_failed"

// stopOnFailure ends the process when err is set. A node whose disk failed holds
// a memory its storage no longer matches: carrying on would let it compute, and
// sign, results no other node computes. Stopped, it restarts from what the disk
// does hold and catches up.
func stopOnFailure(operation string, err error) {
	if err == nil {
		return
	}

	logger.Error("storage failed, stopping the node", "operation", operation, "error", err)
	events.NodeStopping(reasonStorageFailed)
	os.Exit(1)
}

// StopOnDamage ends the process because the storage gave back bytes nobody wrote. It
// is the same case as a failing disk: what the node holds is no longer the state, and
// whatever it computes from it would be its own.
func StopOnDamage(err error) {
	stopOnFailure("read of a damaged entry", err)
}

// stopOnBackgroundFailures makes Pebble report the writes it does on its own,
// outside any call: it would otherwise retry them silently until every write
// blocks.
func stopOnBackgroundFailures() *pebble.EventListener {
	return &pebble.EventListener{
		BackgroundError: func(err error) { stopOnFailure("background write", err) },
	}
}

// pebbleLogger routes Pebble's messages into the node's log. The fatal ones are
// the write-ahead log failures, which no call returns.
type pebbleLogger struct{}

// Infof records what Pebble says about its own housekeeping.
func (pebbleLogger) Infof(format string, args ...any) {
	logger.Debug("pebble", "message", fmt.Sprintf(format, args...))
}

// Fatalf stops the node, as Pebble expects of its logger.
func (pebbleLogger) Fatalf(format string, args ...any) {
	stopOnFailure("write-ahead log", fmt.Errorf(format, args...))
}
