package consensus

import (
	"encoding/hex"
	"errors"
	"slices"
	"sync/atomic"

	"BluePods/internal/logger"
	"BluePods/internal/types"
)

// pendingEntry is a vertex set aside until its parents arrive or its producer
// registers. Its identity and signature were proven before the entry was made.
type pendingEntry struct {
	hash     Hash   // hash is the vertex hash
	data     []byte // data is the serialized vertex
	round    uint64 // round is the vertex round, which orders retries and evictions
	producer Hash   // producer is the vertex producer, whose share holds the entry when it is known
	arrival  uint64 // arrival orders entries of the same round
	recorded bool   // recorded is set while the vertices it names are in the record of names

	// absent is the parent the last check found absent. Until it arrives there is nothing
	// else to check, and the next check starts from it: a vertex names thousands of them.
	absent atomic.Pointer[absentParent]
}

// ref returns the entry as a child names it.
func (e *pendingEntry) ref() vertexRef {
	return vertexRef{hash: e.hash, round: e.round}
}

// parents returns the vertices the entry names.
func (e *pendingEntry) parents() []vertexRef {
	return parentRefs(types.GetRootAsVertex(e.data, 0), e.round)
}

// bufferPendingVertex sets aside a vertex whose identity and signature are proven, and
// records what it names before any share is applied, so the names hold even if the
// vertex itself finds no room. Vertices are deduplicated by hash. The reason is the verdict
// that set it aside. It reports whether the vertex names another that was waiting for a
// name, in which case the caller must retry the buffer.
func (d *DAG) bufferPendingVertex(hash Hash, data []byte, reason error) bool {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	ref := vertexRef{hash: hash, round: types.GetRootAsVertex(data, 0).Round()}
	if !d.worthSettingAside(ref) {
		return false
	}

	entry := d.newPendingEntry(ref, data)
	d.pendingVertices[hash] = entry
	d.pendingShares.bytes += len(entry.data)
	gained := d.recordNames(entry)

	var absent *absentParent
	if errors.As(reason, &absent) {
		d.awaitParent(entry, absent)
	}
	d.settlePendingSharesIfDue()

	logger.Debug("buffered pending vertex",
		"round", entry.round,
		"producer", hex.EncodeToString(entry.producer[:8]),
		"pending", len(d.pendingVertices),
	)

	return gained
}

// newPendingEntry makes the entry of an arriving vertex. Runs under pendingMu.
func (d *DAG) newPendingEntry(ref vertexRef, data []byte) *pendingEntry {
	d.pendingShares.arrivals++

	return &pendingEntry{
		hash:     ref.hash,
		data:     append([]byte(nil), data...), // copied so the caller's buffer is not retained
		round:    ref.round,
		producer: extractProducer(types.GetRootAsVertex(data, 0)),
		arrival:  d.pendingShares.arrivals,
	}
}

// recordNames records what the entry names, unless nobody known answers for it: names serve
// the known producers' history, and anyone can sign vertices that name whatever they like.
// It reports whether another waiting vertex gained its first name. Runs under pendingMu.
func (d *DAG) recordNames(entry *pendingEntry) bool {
	holders := d.holdersOf(entry)
	if !holders.anyBut(strangers) {
		return false
	}
	entry.recorded = true

	return d.nameParents(entry.parents(), holders)
}

// awaitParent holds the entry back until the parent arrives. Runs under pendingMu.
func (d *DAG) awaitParent(entry *pendingEntry, parent *absentParent) {
	if d.pendingVertices[entry.hash] != entry {
		return // it left the buffer since the check
	}

	d.stopAwaiting(entry)
	entry.absent.Store(parent)
	d.pendingChildren[parent.hash] = append(d.pendingChildren[parent.hash], entry)
}

// stopAwaiting takes the entry out of the children of the parent it waits for. Runs under
// pendingMu.
func (d *DAG) stopAwaiting(entry *pendingEntry) {
	parent := entry.absent.Load()
	if parent == nil {
		return
	}

	children := slices.DeleteFunc(d.pendingChildren[parent.hash], func(child *pendingEntry) bool { return child == entry })
	if len(children) == 0 {
		delete(d.pendingChildren, parent.hash)
		return
	}
	d.pendingChildren[parent.hash] = children
}

// highestPendingRound returns the greatest round among the buffered vertices of
// known producers, or 0 when there is none. It measures how far ahead of the commit
// cursor the received-but-unpromotable frontier sits, so the wait-stall recovery can
// tell a deep catch-up gap (a block of rounds never delivered, sitting below a far
// buffered frontier) from an ordinary one-layer wait. An unknown producer answers to
// nobody for the round it announces, so its entries never size a range request.
func (d *DAG) highestPendingRound() uint64 {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	var highest uint64

	for _, entry := range d.pendingVertices {
		if entry.round > highest && d.validators.Contains(entry.producer) {
			highest = entry.round
		}
	}

	return highest
}

// PurgePendingBeforeRound removes pending vertices whose round is before minRound, and
// the names only they could have made. These vertices have parents that predate the
// snapshot and will never resolve. What a remaining vertex names stays named, the
// parents just below minRound included. Returns the number of purged vertices.
func (d *DAG) PurgePendingBeforeRound(minRound uint64) int {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	purged := 0
	for hash, entry := range d.pendingVertices {
		if entry.round < minRound {
			d.dropPending(hash)
			purged++
		}
	}

	for ref := range d.pendingShares.names {
		if ref.round+1 < minRound {
			delete(d.pendingShares.names, ref)
		}
	}
	d.lowerSettledLoad()

	if purged > 0 {
		logger.Info("purged orphan pending vertices",
			"purged", purged,
			"remaining", len(d.pendingVertices),
			"minRound", minRound,
		)
	}

	return purged
}

// removePendingVertex removes a vertex from the pending buffer.
func (d *DAG) removePendingVertex(hash Hash) {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	d.dropPending(hash)
	d.lowerSettledLoad()
}

// forgetStoredVertex removes from the pending buffer a vertex that reached the store,
// and its name with it: nothing waits for it any more.
func (d *DAG) forgetStoredVertex(hash Hash, round uint64) {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	d.dropPending(hash)
	delete(d.pendingShares.names, vertexRef{hash: hash, round: round})
	d.lowerSettledLoad()
}

// dropPending takes an entry out of the buffer. What it named stays recorded. Runs
// under pendingMu.
func (d *DAG) dropPending(hash Hash) {
	entry, exists := d.pendingVertices[hash]
	if !exists {
		return
	}

	delete(d.pendingVertices, hash)
	d.pendingShares.bytes -= len(entry.data)
	d.stopAwaiting(entry)
}
