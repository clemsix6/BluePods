package recent

import (
	"cmp"
	"maps"
	"math"
	"slices"

	"BluePods/internal/consensus"
)

// model is the plain counterpart of a window: it keeps everything it was told in slices, in
// order, and computes each answer from scratch.
type model struct {
	stored    []toldVertex    // stored holds every vertex this node stored, those the window ignores included
	start     uint64          // start is the first round decided; answers are cut to the window's own start
	vertices  []toldVertex    // vertices holds every vertex told since the first decision
	decided   []*decidedRound // decided holds every decided round
	learned   []learned       // learned holds what the holders said
	submitted []submitted     // submitted holds the transactions received
	firsts    *firsts         // firsts follows the first round of each producer
	step      int             // step numbers what is told
}

// toldVertex is a vertex, with when it was told.
type toldVertex struct {
	consensus.StoredVertex     // StoredVertex is what was told of the vertex
	step                   int // step is when it was told
}

// decidedRound is a decided round, with when it was told.
type decidedRound struct {
	*consensus.DecidedRound     // DecidedRound is what was told
	step                    int // step is when it was told
}

// learned is what holders said of a transaction.
type learned struct {
	hash    consensus.Hash    // hash is the transaction
	outcome consensus.Outcome // outcome is what they said
	doubt   Doubt             // doubt is why they said nothing
}

// submitted is a transaction received, with when.
type submitted struct {
	hash consensus.Hash // hash is the transaction
	step int            // step is when it was received
}

// glimpse tells a vertex too far ahead to be held: it only says that the node is late.
func (m *model) glimpse(v consensus.StoredVertex) {
	m.step++
	m.stored = append(m.stored, toldVertex{v, m.step})
}

// store tells a vertex.
func (m *model) store(v consensus.StoredVertex) {
	m.glimpse(v)
	if len(m.decided) > 0 {
		m.vertices = append(m.vertices, toldVertex{v, m.step})
	}
}

// decide tells a decided round.
func (m *model) decide(r *consensus.DecidedRound) {
	m.step++
	if len(m.decided) == 0 {
		m.start = r.Round
	}

	m.decided = append(m.decided, &decidedRound{r, m.step})
	for _, v := range r.Vertices {
		m.vertices = append(m.vertices, toldVertex{v, m.step})
	}
}

// round computes what is known of a round.
func (m *model) round(number uint64) Round {
	round := Round{Number: number}
	weights := map[consensus.Hash]uint64{}

	for _, v := range m.verticesOf(number, m.step) {
		round.Vertices = append(round.Vertices, Vertex{Hash: v.Hash, Producer: &v.Producer, At: v.At, Txs: v.Txs})
		weights[v.Producer] = max(weights[v.Producer], v.Weight)
	}
	for _, weight := range weights {
		round.Signed += weight
	}
	for _, told := range m.vertices {
		if told.Round == number && told.Total != 0 {
			round.Total = told.Total
		}
	}
	if round.Total != 0 {
		round.Signed = min(round.Signed, round.Total)
	}
	if with := m.finalizer(number); with != nil {
		round.FinalWith, round.FinalAt, round.FinalAfter = with.Round, with.At, m.finalAfter(number, with)
	}

	for _, r := range m.decided {
		if r.Round == number {
			round.State = RoundSkipped
			if r.Committed {
				round.State, round.Clock = RoundCommitted, r.Clock
			}
		}
		for _, tx := range r.Txs {
			if tx.VertexRound == number && tx.Outcome == consensus.OutcomeRefused {
				round.Refused++
			} else if tx.VertexRound == number {
				round.Executed++
			}
		}
	}

	return round
}

// holders returns the last set told for an epoch, nil when it has no round from a round on.
func (m *model) holders(epoch, from uint64) *consensus.ValidatorSet {
	for _, r := range slices.Backward(m.decided) {
		if r.Epoch == epoch && r.Round >= from {
			return r.Holders
		}
	}

	return nil
}

// finalizer returns the first committed round above a round, nil when there is none.
func (m *model) finalizer(number uint64) *decidedRound {
	for _, r := range m.decided {
		if r.Committed && r.Round > number {
			return r
		}
	}

	return nil
}

// verticesOf returns the vertices of a round as they were known at a step.
func (m *model) verticesOf(number uint64, step int) []consensus.StoredVertex {
	var vertices []consensus.StoredVertex

	for _, told := range m.vertices {
		if told.Round != number || told.step > step {
			continue
		}

		i := slices.IndexFunc(vertices, func(v consensus.StoredVertex) bool { return v.Hash == told.Hash })
		if i < 0 {
			vertices = append(vertices, told.StoredVertex)
			continue
		}

		v := &vertices[i]
		v.At, v.Weight = cmp.Or(v.At, told.At), cmp.Or(v.Weight, told.Weight)
	}

	return vertices
}

// txs returns the transactions decided from a round on, latest first, as they are known.
func (m *model) txs(from uint64) []Tx {
	var txs []Tx

	for _, r := range m.decided {
		for i, decided := range r.Txs {
			if r.Round >= from {
				tx := Tx{DecidedTx: decided, Position: Position{Round: r.Round, Index: uint32(i)}}
				m.tellOutcome(&tx)
				txs = append(txs, tx)
			}
		}
	}
	slices.Reverse(txs)

	return txs
}

// tellOutcome gives a transaction the first outcome learned, or the last doubt before it.
func (m *model) tellOutcome(tx *Tx) {
	if tx.Scope != consensus.ScopeHolders || tx.Outcome != consensus.OutcomeUnknown {
		return
	}
	if tx.AskReplication == 0 {
		tx.Doubt = DoubtTooFew
	}

	for _, l := range m.learned {
		if l.hash != tx.Hash {
			continue
		}
		tx.Outcome, tx.Doubt = l.outcome, l.doubt
		if l.outcome == consensus.OutcomeFailed {
			tx.Reason = consensus.FailRevert
		}
		if l.outcome != consensus.OutcomeUnknown {
			return
		}
	}
}

// presence returns how present a producer was over the decided rounds, from a round on.
func (m *model) presence(producer consensus.Hash, from uint64) Presence {
	var rounds []uint64
	var last uint64

	for _, v := range m.vertices {
		decided := v.Round <= m.decided[len(m.decided)-1].Round
		if decided && v.Producer == producer && v.Round >= from && !slices.Contains(rounds, v.Round) {
			rounds = append(rounds, v.Round)
			last = max(last, v.Round)
		}
	}

	if len(rounds) == 0 {
		return Presence{}
	}

	return Presence{First: max(from, m.firsts.first[producer]), Last: last, Signed: uint32(len(rounds))}
}

// firsts follows the first decided round each producer signed, forgotten once none it signed
// is held. It depends on what the window held at each moment, so it is kept as things happen.
type firsts struct {
	size    uint64                             // size is the number of rounds the window holds at most
	start   uint64                             // start is the oldest round held
	first   map[consensus.Hash]uint64          // first is the first round of a producer
	counted map[consensus.Hash]map[uint64]bool // counted holds the decided rounds it signed
}

// follow applies vertices told and the start the window moved to. The highest round told
// takes its place before they count, and memory is freed after.
func (f *firsts) follow(told []consensus.StoredVertex, highest, decided, start uint64) {
	f.forget(min(start, max(f.start, highest+1-min(f.size, highest+1))))

	for _, v := range told {
		if v.Round < f.start || v.Round > decided {
			continue
		}
		if first, known := f.first[v.Producer]; !known {
			f.first[v.Producer], f.counted[v.Producer] = v.Round, map[uint64]bool{}
		} else {
			f.first[v.Producer] = min(first, v.Round)
		}
		f.counted[v.Producer][v.Round] = true
	}

	f.forget(start)
}

// forget drops the rounds below a new start.
func (f *firsts) forget(start uint64) {
	if start <= f.start {
		return
	}

	f.start = start
	for producer, rounds := range f.counted {
		maps.DeleteFunc(rounds, func(round uint64, _ bool) bool { return round < start })
		if len(rounds) == 0 {
			delete(f.counted, producer)
			delete(f.first, producer)
		}
	}
}

// follow tells the model where the window starts after what was just told.
func (m *model) follow(told []consensus.StoredVertex, highest, start uint64) {
	if len(m.decided) == 0 {
		return
	}

	last := m.decided[len(m.decided)-1].Round
	if len(m.decided) == 1 {
		m.firsts.start = max(m.firsts.start, last)
	}
	m.firsts.follow(told, highest, last, start)
}

// pending returns whether a transaction is received and not decided, and why a copy was refused.
func (m *model) pending(hash consensus.Hash) (reason consensus.FailReason, ok bool) {
	i := slices.IndexFunc(m.submitted, func(s submitted) bool { return s.hash == hash })
	if i < 0 {
		return consensus.FailNone, false
	}

	for _, r := range m.decided {
		if slices.ContainsFunc(r.Txs, func(tx consensus.DecidedTx) bool { return tx.Hash == hash }) {
			return consensus.FailNone, false
		}
		if r.step < m.submitted[i].step {
			continue
		}
		if slices.Contains(r.Repeated, hash) {
			return consensus.FailNone, false
		}
		for _, refused := range r.Refused {
			if refused.Hash == hash {
				reason = refused.Reason
			}
		}
	}

	return reason, true
}

// beat is one decided round placed in network time.
type beat struct {
	clock    int64   // clock is the network time it is counted at, 0 when unknown
	executed uint32  // executed counts its transactions not refused
	refused  uint32  // refused counts the others
	finals   []int32 // finals are the times to final it gave
}

// beats places every decided round in network time.
func (m *model) beats() []beat {
	var beats []beat
	var clocks []int64
	var clock int64

	for _, r := range m.decided {
		if r.Committed {
			clocks = append(clocks, r.Clock)
		}
		if len(clocks) >= clockCount {
			last := slices.Clone(clocks[len(clocks)-clockCount:])
			slices.Sort(last)
			clock = max(clock, last[clockCount/2])
		}

		b := beat{clock: clock, finals: m.finalsOf(r)}
		for _, tx := range r.Txs {
			if tx.Outcome == consensus.OutcomeRefused {
				b.refused++
			} else {
				b.executed++
			}
		}
		beats = append(beats, b)
	}

	return beats
}

// catchingUp reports whether a decided round was well below those stored when it was decided.
func (m *model) catchingUp(r *decidedRound) bool {
	return slices.ContainsFunc(m.stored, func(v toldVertex) bool {
		return v.step < r.step && v.Round > r.Round+catchUpLag
	})
}

// finalAfter returns the time to final of a round made final by a decision, 0 when it could
// not be measured then.
func (m *model) finalAfter(number uint64, with *decidedRound) int64 {
	vertices := m.verticesOf(number, with.step)
	if len(vertices) == 0 || m.catchingUp(with) {
		return 0
	}

	first := int64(math.MaxInt64)
	for _, v := range vertices {
		first = min(first, v.At)
	}
	if first == 0 || first > with.At {
		return 0
	}

	return max(with.At-first, 1)
}

// finalsOf returns the times to final of the rounds a decision made final.
func (m *model) finalsOf(r *decidedRound) []int32 {
	var finals []int32

	for number := m.start; number < r.Round; number++ {
		if m.finalizer(number) != r {
			continue
		}
		if final := m.finalAfter(number, r); final != 0 {
			finals = append(finals, int32(final))
		}
	}

	return finals
}

// status computes the rates, the median and the curve.
func (m *model) status() Status {
	latest := m.decided[len(m.decided)-1]
	status := Status{PublishedState: latest.State, CatchingUp: m.catchingUp(latest), Final: absent}
	beats := m.beats()

	var finals []int32
	for _, b := range beats {
		finals = append(finals, b.finals...)
	}
	if !status.CatchingUp {
		status.Final = middle(finals[max(0, len(finals)-finalCount):])
	}

	known := slices.IndexFunc(beats, func(b beat) bool { return b.clock != 0 })
	if known < 0 {
		return status
	}

	first, last := beats[known].clock, beats[len(beats)-1].clock
	status.Rated = last-first >= ratePeriod
	for step := max(first/curveStep, last/curveStep-curvePoints+1); step <= last/curveStep; step++ {
		status.Curve = append(status.Curve, pointOf(beats, step, curveStep))
	}

	if status.Rated {
		const length = ratePeriod / rateSteps
		for step := last/length - rateSteps + 1; step <= last/length; step++ {
			point := pointOf(beats, step, length)
			status.RoundsMilli += point.Rounds * 1_000 * 1_000 / ratePeriod
			status.ExecutedMilli += point.Executed * 1_000 * 1_000 / ratePeriod
		}
	}

	return status
}

// pointOf gathers the rounds of one step of network time.
func pointOf(beats []beat, step, length int64) CurvePoint {
	point := CurvePoint{At: step * length}
	var finals []int32

	for _, b := range beats {
		if b.clock != 0 && b.clock/length == step {
			point.Rounds++
			point.Executed += b.executed
			point.Refused += b.refused
			finals = append(finals, b.finals...)
		}
	}
	point.Final = middle(finals)

	return point
}

// middle returns the median of values, absent when there is none.
func middle(values []int32) int32 {
	if len(values) == 0 {
		return absent
	}

	return slices.Sorted(slices.Values(values))[len(values)/2]
}
