package consensus

import (
	"errors"
	"fmt"

	"BluePods/internal/logger"
	"BluePods/internal/types"
)

const (
	// maxVertexParents bounds how many parents one vertex names. A vertex over it is
	// refused for good, so production obeys it too. Without a bound, one validator could
	// make every node fetch and store as many foreign vertices as it cares to name in a
	// single vertex.
	//
	// It must stay above the largest committee the network is sized for, or a vertex could
	// not cite every member of the round below, and must not exceed maxPendingShareNames, or
	// a share could not hold the names one waiting vertex makes.
	maxVertexParents = 8 << 10

	// maxVertexBytes bounds the serialized size of a vertex, on the same terms. A vertex
	// that is stored gets cited, and every node that missed it must then be able to fetch
	// it: the limit stays well under what one network message carries, so a response always
	// has room for the vertex and what surrounds it.
	maxVertexBytes = 8 << 20
)

// Refusals of the form a vertex takes.
var (
	errVertexSize     = errors.New("too_large")
	errParentCount    = errors.New("too_many_parents")
	errRepeatedParent = errors.New("repeated_parent")
)

// validateParentList checks what a vertex names, from its own bytes: at least one parent
// above round zero and none at it, no more than a vertex may name, and each of them once.
//
// Nothing lies below round zero, so a parent named there could never be stored, and the
// causal batches that reach the vertex would wait for it for good. A parent named twice
// adds nothing and is checked twice.
func validateParentList(v *types.Vertex) error {
	count := v.ParentsLength()

	if round := v.Round(); (count == 0) != (round == 0) {
		return fmt.Errorf("%d parents at round %d:\n%w", count, round, errParentRound)
	}
	if count > maxVertexParents {
		return fmt.Errorf("%d parents, at most %d:\n%w", count, maxVertexParents, errParentCount)
	}

	named := make(map[Hash]bool, count)
	for _, hash := range appendParentHashes(nil, v) {
		if named[hash] {
			return fmt.Errorf("parent %x named twice:\n%w", hash[:8], errRepeatedParent)
		}
		named[hash] = true
	}

	return nil
}

// fillVertex builds this node's vertex of the round over as many pending transactions as
// it may carry, in their order of arrival, and takes those from the queue. The caller holds
// roundMu.
func (d *DAG) fillVertex(round uint64, parents []Hash) (data []byte, txs [][]byte) {
	count := countWithin(d.pendingTxs, maxVertexBytes)

	for {
		txs = d.pendingTxs[:count:count]
		data = d.buildVertex(round, parents, txs)

		if len(data) <= maxVertexBytes || count == 0 {
			d.pendingTxs = d.pendingTxs[count:]
			return data, txs
		}

		if count == 1 {
			logger.Warn("transaction dropped: no vertex can carry it", "bytes", len(txs[0]))
			d.pendingTxs = d.pendingTxs[1:]
			count = countWithin(d.pendingTxs, maxVertexBytes)
			continue
		}

		count /= 2
	}
}

// countWithin returns how many of the first transactions weigh no more than size together,
// and one at least when there is any. A vertex holds little else, so this is close to what
// one can carry.
func countWithin(txs [][]byte, size int) int {
	for i, tx := range txs {
		if size -= len(tx); size < 0 {
			return max(i, 1)
		}
	}

	return len(txs)
}
