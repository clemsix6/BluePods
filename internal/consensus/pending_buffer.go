package consensus

import (
	"encoding/hex"
	"sort"

	"BluePods/internal/logger"
	"BluePods/internal/types"
)

const (
	// maxPendingShareEntries bounds how many vertices one share of the pending
	// buffer holds. A share belongs to one known producer, or to all unknown
	// producers together.
	maxPendingShareEntries = 1024

	// maxPendingShareBytes bounds the serialized size of one share of the pending
	// buffer. It must be no smaller than the largest message the network layer
	// carries, or a legitimate vertex could be too large to ever wait for a parent.
	maxPendingShareBytes = 16 << 20
)

// pendingEntry is a vertex set aside until its parents arrive or its producer
// registers. Its identity and signature were proven before the entry was made.
type pendingEntry struct {
	hash     Hash   // hash is the vertex hash
	data     []byte // data is the serialized vertex
	round    uint64 // round is the vertex round, which orders retries and evictions
	producer Hash   // producer is the vertex producer, which decides the share the entry counts in
}

// bufferPendingVertex sets aside a vertex whose identity and signature are proven,
// then brings its share back within bounds. Vertices are deduplicated by hash.
func (d *DAG) bufferPendingVertex(hash Hash, data []byte) {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	if _, exists := d.pendingVertices[hash]; exists {
		return
	}

	vertex := types.GetRootAsVertex(data, 0)
	entry := pendingEntry{
		hash:     hash,
		data:     append([]byte(nil), data...), // copied so the caller's buffer is not retained
		round:    vertex.Round(),
		producer: extractProducer(vertex),
	}

	d.pendingVertices[hash] = entry
	d.trimPendingShare(entry)

	logger.Debug("buffered pending vertex",
		"round", entry.round,
		"producer", hex.EncodeToString(entry.producer[:8]),
		"pending", len(d.pendingVertices),
	)
}

// trimPendingShare drops the highest rounds of the newcomer's share until the share
// fits its bounds. The lowest rounds complete first, so they are the ones worth
// holding; at equal rounds the newcomer goes, so a resident is never displaced for
// nothing. Dropping an entry is a local memory decision, never a verdict: the vertex
// is accepted like any other when it is delivered again. Runs under pendingMu.
func (d *DAG) trimPendingShare(newcomer pendingEntry) {
	share, size := d.pendingShareOf(newcomer.producer)
	if len(share) <= maxPendingShareEntries && size <= maxPendingShareBytes {
		return
	}

	sort.Slice(share, func(i, j int) bool {
		if share[i].round != share[j].round {
			return share[i].round < share[j].round
		}

		return share[i].hash != newcomer.hash && share[j].hash == newcomer.hash
	})

	for len(share) > maxPendingShareEntries || size > maxPendingShareBytes {
		last := share[len(share)-1]
		share = share[:len(share)-1]
		size -= len(last.data)

		delete(d.pendingVertices, last.hash)
		logger.Debug("evicted pending vertex",
			"round", last.round,
			"producer", hex.EncodeToString(last.producer[:8]),
		)
	}
}

// pendingShareOf returns the entries that count in the producer's share, and their
// total size. Membership is read from the validator set at each call, so an entry
// follows its producer when that producer registers. Runs under pendingMu.
func (d *DAG) pendingShareOf(producer Hash) ([]pendingEntry, int) {
	known := d.validators.Contains(producer)

	var share []pendingEntry
	size := 0

	for _, entry := range d.pendingVertices {
		if entry.producer != producer && (known || d.validators.Contains(entry.producer)) {
			continue
		}

		share = append(share, entry)
		size += len(entry.data)
	}

	return share, size
}

// pendingMissingParents returns the parent hashes the pending buffer is blocked
// on: every parent of a buffered vertex that is neither stored nor itself
// buffered. These are the roots of buffered cascades — a vertex cut mid-broadcast
// is never re-pushed by gossip, its descendants from the peers that hold it pile
// up here, and the stored frontier stays causally closed, so no store walk can
// surface the gap. Only an explicit fetch of these hashes can. Deduplicated;
// order is not significant (the fetcher deduplicates in flight).
func (d *DAG) pendingMissingParents() []Hash {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	seen := make(map[Hash]bool)
	var missing []Hash

	for _, entry := range d.pendingVertices {
		vertex := types.GetRootAsVertex(entry.data, 0)

		for _, parent := range appendParentHashes(nil, vertex) {
			if seen[parent] {
				continue
			}
			seen[parent] = true

			if _, buffered := d.pendingVertices[parent]; buffered || d.store.has(parent) {
				continue
			}

			missing = append(missing, parent)
		}
	}

	return missing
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

// pendingParentSnapshot copies each buffered vertex's parent links into a plain map
// (hash -> parent hashes) under pendingMu, so a causal walk can consult the pending
// buffer without holding the pending lock across the store lock. Order is not
// significant; the walk deduplicates.
func (d *DAG) pendingParentSnapshot() map[Hash][]Hash {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	snapshot := make(map[Hash][]Hash, len(d.pendingVertices))
	for hash, entry := range d.pendingVertices {
		snapshot[hash] = appendParentHashes(nil, types.GetRootAsVertex(entry.data, 0))
	}

	return snapshot
}

// missingCausalAncestry surfaces the anchor's absent causal ancestry across the store
// and the pending buffer in one pass. It returns the truly-absent roots to fetch and
// whether the gap sits behind a buffered cascade, composing a pending-parent snapshot
// with the store walk so a deep gap is requested whole rather than one frontier layer
// per stalled tick.
func (d *DAG) missingCausalAncestry(anchor Hash) ([]Hash, bool) {
	return d.store.missingCausalRoots(anchor, d.pendingParentSnapshot())
}

// PurgePendingBeforeRound removes pending vertices whose round is before minRound.
// These vertices have parents that predate the snapshot and will never resolve.
// Returns the number of purged vertices.
func (d *DAG) PurgePendingBeforeRound(minRound uint64) int {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	purged := 0
	for hash, entry := range d.pendingVertices {
		if entry.round < minRound {
			delete(d.pendingVertices, hash)
			purged++
		}
	}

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

	delete(d.pendingVertices, hash)
}
