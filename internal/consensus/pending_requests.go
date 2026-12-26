package consensus

import (
	"slices"
)

const (
	// maxPendingShareRequests bounds how many missing parents one share asks for at each
	// stalled tick. Each share has its own allowance, so invented parents only use up
	// that of the producer that invented them.
	maxPendingShareRequests = 64
)

// pendingMissingParents returns the parent hashes to ask peers for: those that a waiting
// vertex or the commit loop names and that are neither stored nor buffered. These are
// the roots of buffered cascades. A vertex cut mid-broadcast is never pushed again by
// gossip, its descendants pile up here, and the stored frontier stays causally closed,
// so only an explicit fetch of these hashes can fill the gap.
//
// The order matters, since a fetcher may carry only the first ones: shares take turns,
// each with its lowest rounds first, and another share starts at each call. Invented
// parents therefore cost the share that names them its own turns and nothing else.
//
// It asks for nothing at some of the ticks, all the more often as there is more to read. The
// requests sent before are still under way, or will be sent again.
func (d *DAG) pendingMissingParents() []Hash {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	if d.pendingShares.rest > 0 {
		d.pendingShares.rest--
		return nil
	}

	// Shares are applied first: a request on behalf of a share needs every holder.
	d.pendingShares.rest = d.settlePendingShares() / namesPerTick

	queues := d.requestsByShare()
	if len(queues) == 0 {
		return nil
	}

	start := d.pendingShares.nextAsking % len(queues)
	d.pendingShares.nextAsking++

	return takeTurns(slices.Concat(queues[start:], queues[:start]))
}

// requestsByShare returns what each share asks for, lowest rounds first, leaving out the
// shares that miss nothing. Runs under pendingMu.
func (d *DAG) requestsByShare() [][]Hash {
	room := shareRoom{count: maxPendingShareRequests}
	var queues [][]Hash

	for _, ref := range d.absentNames() {
		takers := room.admit(d.pendingShares.names[ref].holders, 0)
		if takers.empty() {
			continue
		}

		if d.store.has(ref.hash) {
			delete(d.pendingShares.names, ref) // stored since it was named
			continue
		}

		takers.each(nil, func(slot int) {
			for len(queues) <= slot {
				queues = append(queues, nil)
			}
			queues[slot] = append(queues[slot], ref.hash)
		})
	}

	return slices.DeleteFunc(queues, func(queue []Hash) bool { return len(queue) == 0 })
}

// takeTurns merges the queues, one hash from each in turn. A queue whose next hash was
// already taken for another passes on to the one after it.
func takeTurns(queues [][]Hash) []Hash {
	taken := make(map[Hash]bool)
	var merged []Hash

	for len(queues) > 0 {
		for i, queue := range queues {
			for len(queue) > 0 && taken[queue[0]] {
				queue = queue[1:]
			}
			if len(queue) > 0 {
				taken[queue[0]] = true
				merged = append(merged, queue[0])
				queue = queue[1:]
			}
			queues[i] = queue
		}

		queues = slices.DeleteFunc(queues, func(queue []Hash) bool { return len(queue) == 0 })
	}

	return merged
}

// absentNames returns the named vertices that are not buffered, from the lowest round
// up. Runs under pendingMu.
func (d *DAG) absentNames() []vertexRef {
	var absent []vertexRef
	for ref := range d.pendingShares.names {
		if d.pendingVertices[ref.hash] == nil {
			absent = append(absent, ref)
		}
	}
	sortRefs(absent)

	return absent
}
