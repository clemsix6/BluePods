package consensus

import (
	"errors"
	"sort"

	"BluePods/internal/logger"
	"BluePods/internal/types"
)

// processPendingVertices retries vertices whose parents may now be available, whose
// producer may have registered, or which may have been named.
// Processes in a loop until no more progress is made.
func (d *DAG) processPendingVertices() {
	for d.tryProcessPending() > 0 {
	}
}

// tryProcessPending attempts to process all pending vertices once.
// Vertices are sorted by round so parents are processed before children.
// Returns the number of vertices successfully processed.
func (d *DAG) tryProcessPending() int {
	processed := 0

	for _, entry := range d.snapshotPendingSorted() {
		if d.retryPending(entry) {
			processed++
		}
	}

	return processed
}

// retryPending validates one buffered vertex again and stores it when nothing blocks
// it any more. What its own bytes settle is not checked again: that was done before it
// was buffered. Returns true if the vertex was stored.
func (d *DAG) retryPending(entry *pendingEntry) bool {
	if parent := entry.absent.Load(); parent != nil && !d.store.has(parent.hash) {
		return false
	}

	vertex := types.GetRootAsVertex(entry.data, 0)

	err := d.validateInContext(vertex)
	quarantined := isQuarantineVerdict(err)

	if err != nil && !quarantined {
		// Keep in buffer if parents are missing or producer is unknown. These
		// conditions resolve when the parents arrive, or when the producer registers
		// or the vertex is named.
		var absent *absentParent
		if errors.As(err, &absent) {
			entry.absent.Store(absent)
			return false
		}
		if d.isUnknownProducerError(err) {
			return false
		}

		// Other validation error, remove from buffer
		d.removePendingVertex(entry.hash)
		logger.Debug("pending vertex rejected", "round", entry.round, "error", err)
		return false
	}

	stored := d.storePending(vertex, entry, quarantined)
	d.forgetStoredVertex(entry.hash, entry.round)

	return stored
}

// storePending adds a validated pending vertex to the store. Returns false if the
// vertex was already there.
func (d *DAG) storePending(vertex *types.Vertex, entry *pendingEntry, quarantined bool) bool {
	// Same mark-before-vertex ordering as AddVertex, and for the same reason:
	// both writes are pebble.NoSync, so the vq/ mark must be durable-ordered
	// ahead of the vertex, not after it. A WAL truncation here can only leave
	// an orphan mark for a vertex that never made it into the store —
	// harmless — never a stored proven-liar vertex with its verdict lost.
	if quarantined {
		d.store.markQuarantined(entry.hash)
	}

	if !d.store.add(entry.data, entry.hash, entry.round, entry.producer) {
		return false
	}

	if quarantined {
		d.reportQuarantine(vertex, entry.hash, entry.producer, entry.round)
	}

	d.onVertexAdded(entry.round)
	logger.Debug("processed pending vertex", "round", entry.round)

	return true
}

// snapshotPendingSorted returns a copy of pending vertices sorted by round.
// Lower rounds are processed first so parents are resolved before children.
func (d *DAG) snapshotPendingSorted() []*pendingEntry {
	d.pendingMu.Lock()
	entries := make([]*pendingEntry, 0, len(d.pendingVertices))

	for _, entry := range d.pendingVertices {
		entries = append(entries, entry)
	}

	d.pendingMu.Unlock()

	sort.Slice(entries, func(i, j int) bool {
		return entries[i].round < entries[j].round
	})

	return entries
}
