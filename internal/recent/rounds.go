package recent

import (
	"slices"
	"unsafe"

	"BluePods/internal/consensus"
)

const (
	// roundSize is the memory of a round without what it holds.
	roundSize = int(unsafe.Sizeof(roundEntry{}))

	// vertexSize is the memory of one vertex.
	vertexSize = int(unsafe.Sizeof(consensus.StoredVertex{}))
)

// RoundState says what became of the anchor of a round.
type RoundState uint8

const (
	RoundOpen      RoundState = iota // RoundOpen means the round is not decided
	RoundCommitted                   // RoundCommitted means its anchor was committed
	RoundSkipped                     // RoundSkipped means its anchor was skipped
)

// Round is what a node knows of one round.
type Round struct {
	Number    uint64                   // Number is the round
	FinalWith uint64                   // FinalWith is the round whose anchor made it final, 0 while it is not
	State     RoundState               // State says what became of its anchor
	Clock     int64                    // Clock is the clock its anchor signed, in Unix milliseconds, 0 when unknown
	FinalAt   int64                    // FinalAt is when this node saw it become final, in Unix milliseconds of its own clock
	Signed    uint64                   // Signed is the weight of its distinct producers, never above a Total that is known
	Total     uint64                   // Total is the weight of all the holders of its epoch as last told, 0 when unknown
	Executed  uint32                   // Executed counts the transactions of its vertices decided and not refused; it claims no success, and may grow once the round is final
	Refused   uint32                   // Refused counts the transactions of its vertices refused; it may grow once the round is final
	Vertices  []consensus.StoredVertex // Vertices are its vertices, in the order this node learned them
}

// roundEntry is a round with what the window files under it.
type roundEntry struct {
	Round              // Round is what readers get; Vertices is only appended to, or replaced
	weight  uint64     // weight adds up the weights of its distinct producers, each as it was first told
	firstAt int64      // firstAt is the earliest known arrival of a vertex, 0 when none is known
	decided []*Tx      // decided holds the transactions this round decided, by rank
	carried []Position // carried locates in order the transactions its vertices hold
	epoch   uint64     // epoch is the epoch whose holders this round keeps
	keeps   bool       // keeps is true when this round counts in the holders of epoch
	bytes   int        // bytes is the memory counted under this round
}

// presence counts the rounds of the window a producer signed.
type presence struct {
	last    uint64 // last is the highest of those rounds
	signed  uint32 // signed is their number
	dropped uint64 // dropped is one more than the last round taken off, so that two vertices of one round count once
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

// Presence returns the last round a producer signed and how many it signed, over the rounds held.
func (w *Window) Presence(producer consensus.Hash) (last uint64, signed uint32) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	p := w.signers[producer]
	if p == nil {
		return 0, 0
	}

	return p.last, p.signed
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

	w.keepHolders(entry, r.Epoch, set)

	for _, v := range r.Vertices {
		if v.Round >= w.start && v.Round <= r.Round {
			w.addVertex(v)
		}
	}

	w.draft.addRound(r.Round)
}

// addVertex records a vertex, or completes the one already recorded.
func (w *Window) addVertex(v consensus.StoredVertex) {
	entry := w.ensure(v.Round)
	known, signed, weighed := entry.find(v)
	if known >= 0 {
		w.completeVertex(entry, known, v, weighed)
		return
	}

	held := cap(entry.Vertices)
	entry.Vertices = append(entry.Vertices, v)
	entry.weigh(v, weighed)
	entry.arrive(v.At)
	w.charge(entry, (cap(entry.Vertices)-held)*vertexSize)

	if !signed {
		w.countSigner(v.Producer, v.Round)
	}

	w.draft.addVertex(entry, VertexEntry{Producer: w.producerNumber(v.Producer), Txs: v.Txs, At: v.At})
}

// completeVertex fills what was not known of a recorded vertex. A correction replaces the
// slice, since readers may hold it. Only what it changes of the round is announced.
func (w *Window) completeVertex(entry *roundEntry, known int, told consensus.StoredVertex, weighed bool) {
	signed, total := entry.Signed, entry.Total
	entry.weigh(told, weighed)

	if v := complete(entry.Vertices[known], told); v != entry.Vertices[known] {
		held := cap(entry.Vertices)
		entry.Vertices = slices.Clone(entry.Vertices)
		entry.Vertices[known] = v
		entry.arrive(v.At)
		w.charge(entry, (cap(entry.Vertices)-held)*vertexSize)
	}

	if entry.Signed != signed || entry.Total != total {
		w.draft.addRound(entry.Number)
	}
}

// find returns the place of a vertex, -1 when it is new, whether its producer already
// signed the round, and whether the weight of that producer is already counted.
func (e *roundEntry) find(v consensus.StoredVertex) (known int, signed, weighed bool) {
	known = -1

	for i := range e.Vertices {
		held := &e.Vertices[i]
		if held.Hash == v.Hash {
			known = i
		}

		if held.Producer == v.Producer {
			signed = true
			weighed = weighed || held.Weight > 0
		}
	}

	return known, signed, weighed
}

// complete fills what was not known of a vertex, and keeps what was.
func complete(held, told consensus.StoredVertex) consensus.StoredVertex {
	if held.At == 0 {
		held.At = told.At
	}

	if held.Weight == 0 {
		held.Weight = told.Weight
	}

	if held.Total == 0 {
		held.Total = told.Total
	}

	return held
}

// weigh adds to the round what a vertex says of its weight. The holders may
// grow between two vertices: the last total told wins, and bounds what signed.
func (e *roundEntry) weigh(v consensus.StoredVertex, weighed bool) {
	if !weighed {
		e.weight += v.Weight
	}

	if v.Total != 0 {
		e.Total = v.Total
	}

	e.Signed = e.weight
	if e.Total != 0 {
		e.Signed = min(e.weight, e.Total)
	}
}

// arrive keeps the earliest arrival known of a vertex of the round.
func (e *roundEntry) arrive(at int64) {
	if at != 0 && (e.firstAt == 0 || at < e.firstAt) {
		e.firstAt = at
	}
}

// countSigner counts one more round signed by a producer.
func (w *Window) countSigner(producer consensus.Hash, round uint64) {
	p := w.signers[producer]
	if p == nil {
		p = &presence{}
		w.signers[producer] = p
	}

	p.last = max(p.last, round)
	p.signed++
}

// dropVertices takes a dropped round off the presence of its producers.
func (w *Window) dropVertices(entry *roundEntry) {
	for i := range entry.Vertices {
		w.visited++

		producer := entry.Vertices[i].Producer
		p := w.signers[producer]
		if p == nil || p.dropped == entry.Number+1 {
			continue
		}

		p.dropped = entry.Number + 1
		p.signed--
		if p.signed == 0 {
			delete(w.signers, producer)
		}
	}
}
