package consensus

import (
	"errors"
	"sort"

	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/types"
)

// processPendingVertices retries every waiting vertex, whatever it waits for: its parents
// may now be stored, its producer may have registered, or it may have been named. Vertices
// are sorted by round so parents are processed before children.
func (d *DAG) processPendingVertices() {
	for _, entry := range d.snapshotPendingSorted() {
		d.retryPending(entry)
	}
}

// releaseChildren retries the vertices that waited for the one just stored, then those that
// waited for them, and so on up. The others have nothing new to check, and retrying them at
// each arrival would keep a late node from ever catching up. A vertex set aside while its
// parent was being stored is missed here, and left to the next full pass.
func (d *DAG) releaseChildren(hash Hash) {
	for stored := []Hash{hash}; len(stored) > 0; stored = stored[1:] {
		for _, child := range d.takeChildren(stored[0]) {
			if d.retryPending(child) {
				stored = append(stored, child.hash)
			}
		}
	}
}

// takeChildren returns the vertices that wait for the given parent, and forgets that they do.
func (d *DAG) takeChildren(hash Hash) []*pendingEntry {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	children := d.pendingChildren[hash]
	delete(d.pendingChildren, hash)

	return children
}

// retryPending validates one buffered vertex again and stores it when nothing blocks
// it any more. What its own bytes settle is not checked again: that was done before it
// was buffered. Returns true if the vertex was stored.
func (d *DAG) retryPending(entry *pendingEntry) bool {
	found := 0
	if parent := entry.absent.Load(); parent != nil {
		if !d.store.has(parent.hash) {
			return false
		}
		found = parent.place
	}

	vertex := types.GetRootAsVertex(entry.data, 0)

	err := d.validateInContext(vertex, found)
	quarantined := isQuarantineVerdict(err)

	if err != nil && !quarantined {
		d.keepOrRefuse(entry, err)
		return false
	}

	stored := d.storePending(vertex, entry, quarantined)
	d.forgetStoredVertex(entry.hash, entry.round)

	return stored
}

// keepOrRefuse leaves an entry in the buffer when what blocks it can still resolve, a
// parent that arrives, a producer that registers or a name it gains, and drops it otherwise.
func (d *DAG) keepOrRefuse(entry *pendingEntry, reason error) {
	var absent *absentParent
	if errors.As(reason, &absent) {
		d.pendingMu.Lock()
		d.awaitParent(entry, absent)
		d.pendingMu.Unlock()
		return
	}
	if d.isUnknownProducerError(reason) {
		return
	}

	d.removePendingVertex(entry.hash)
	logger.Debug("pending vertex rejected", "round", entry.round, "error", reason)
	events.VertexRejected(entry.hash, classifyRejection(reason))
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
	} else {
		events.VertexReceived(entry.hash, entry.producer, entry.round)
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
