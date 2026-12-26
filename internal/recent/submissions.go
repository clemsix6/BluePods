package recent

import (
	"container/list"

	"BluePods/internal/consensus"
)

// defaultSubmissions is the number of undecided transactions a node remembers at most.
const defaultSubmissions = 50_000

// submission is a transaction received here and not decided.
type submission struct {
	hash    consensus.Hash       // hash identifies the transaction
	refused consensus.FailReason // refused is why a copy of it was refused, FailNone when none was
}

// submissions holds the undecided transactions in bounded number, the oldest leaving first.
type submissions struct {
	limit  int                              // limit is the number held at most
	order  *list.List                       // order holds them in order of arrival
	byHash map[consensus.Hash]*list.Element // byHash finds one by its hash
}

// newSubmissions returns an empty set of at most limit submissions.
func newSubmissions(limit int) submissions {
	return submissions{limit: limit, order: list.New(), byHash: make(map[consensus.Hash]*list.Element)}
}

// add records a hash, unless it is there already.
func (s *submissions) add(hash consensus.Hash) {
	if _, known := s.byHash[hash]; known {
		return
	}

	s.byHash[hash] = s.order.PushBack(&submission{hash: hash})
	if s.order.Len() > s.limit {
		s.remove(s.order.Front().Value.(*submission).hash)
	}
}

// remove forgets a hash.
func (s *submissions) remove(hash consensus.Hash) {
	if element, known := s.byHash[hash]; known {
		s.order.Remove(element)
		delete(s.byHash, hash)
	}
}

// Submit records a transaction this node received. One decided already stays decided.
func (w *Window) Submit(hash consensus.Hash) {
	w.mu.Lock()
	defer w.mu.Unlock()

	if _, decided := w.index[hash]; !decided {
		w.pending.add(hash)
	}
}

// Pending reports whether a transaction was received here and is not decided. If a copy of it
// was refused, the reason comes along: it proves nothing about the transaction itself.
func (w *Window) Pending(hash consensus.Hash) (refused consensus.FailReason, ok bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	element, ok := w.pending.byHash[hash]
	if !ok {
		return consensus.FailNone, false
	}

	return element.Value.(*submission).refused, true
}

// settle applies a decided round to the submissions. A refused copy only leaves its reason
// on a pending hash, since anyone can put a known hash on a bad copy.
func (w *Window) settle(r *consensus.DecidedRound) {
	for i := range r.Txs {
		w.pending.remove(r.Txs[i].Hash)
	}

	for _, hash := range r.Repeated {
		w.pending.remove(hash)
	}

	for _, refused := range r.Refused {
		if element, known := w.pending.byHash[refused.Hash]; known {
			element.Value.(*submission).refused = refused.Reason
		}
	}
}
