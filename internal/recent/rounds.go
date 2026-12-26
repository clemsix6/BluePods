package recent

import (
	"slices"
	"unsafe"

	"BluePods/internal/consensus"
)

// roundSize is the memory of a round without what it holds.
const roundSize = int(unsafe.Sizeof(roundEntry{}))

// RoundState says what became of the anchor of a round.
type RoundState uint8

const (
	RoundOpen      RoundState = iota // RoundOpen means the round is not decided
	RoundCommitted                   // RoundCommitted means its anchor was committed
	RoundSkipped                     // RoundSkipped means its anchor was skipped
)

// Round is what a node knows of one round.
type Round struct {
	Number     uint64     // Number is the round
	FinalWith  uint64     // FinalWith is the round whose anchor made it final, 0 while it is not
	State      RoundState // State says what became of its anchor
	Clock      int64      // Clock is the clock its anchor signed, in Unix milliseconds, 0 when unknown
	FinalAt    int64      // FinalAt is when this node saw it become final, in Unix milliseconds of its own clock
	FinalAfter int64      // FinalAfter is the time from its first arrival to its finality, in milliseconds of this node's clock, measured once when it becomes final; 0 when it was not measured, at least 1 otherwise
	Signed     uint64     // Signed is the weight of its distinct producers, never above a Total that is known
	Total      uint64     // Total is the weight of all the holders of its epoch as last told, 0 when unknown
	Executed   uint32     // Executed counts the transactions of its vertices decided and not refused; it claims no success, and may grow once the round is final
	Refused    uint32     // Refused counts the transactions of its vertices refused; it may grow once the round is final
	Vertices   []Vertex   // Vertices are its vertices, in the order this node learned them
}

// roundEntry is a round with what the window files under it.
type roundEntry struct {
	Round              // Round is what readers get; Vertices is only appended to, or replaced
	weight  uint64     // weight adds up the weights of its distinct producers, each as it was first told
	decided []*Tx      // decided holds the transactions this round decided, by rank
	carried []Position // carried locates in order the transactions its vertices hold
	epoch   uint64     // epoch is the epoch whose holders this round keeps
	keeps   bool       // keeps is true when this round counts in the holders of epoch
	bytes   int        // bytes is the memory counted under this round
}

// Rounds returns at most limit rounds below before, latest first.
func (w *Window) Rounds(before uint64, limit int) []Round {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.latestRounds(before, limit)
}

// latestRounds is Rounds under the lock. Only rounds above the last decided one may be
// missing, so it passes over a bounded number of them.
func (w *Window) latestRounds(before uint64, limit int) []Round {
	var page []Round

	for next := min(before, w.top+1); next > w.start && len(page) < limit; next-- {
		if entry := w.at(next - 1); entry != nil {
			page = append(page, entry.view())
		}
	}

	return page
}

// Round returns one round.
func (w *Window) Round(number uint64) (Round, bool) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	entry := w.at(number)
	if entry == nil {
		return Round{}, false
	}

	return entry.view(), true
}

// view returns the round as a reader may keep it: vertices recorded later are out of its reach.
func (e *roundEntry) view() Round {
	round := e.Round
	round.Vertices = slices.Clip(round.Vertices)

	return round
}

// fileRound records the decision of a round and the vertices it names.
func (w *Window) fileRound(r *consensus.DecidedRound, set *epochHolders) {
	entry := w.ensure(r.Round)
	entry.State, entry.Clock = RoundSkipped, 0
	if r.Committed {
		entry.State, entry.Clock = RoundCommitted, r.Clock
	}

	w.countSigners(entry)
	w.keepHolders(entry, r.Epoch, set)

	for _, v := range r.Vertices {
		if v.Round >= w.start && v.Round <= r.Round {
			w.addVertex(v)
		}
	}

	w.draft.addRound(r.Round)
}
