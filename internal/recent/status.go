package recent

import (
	"slices"
	"time"

	"BluePods/internal/consensus"
)

const (
	// clockCount is the number of anchor clocks whose median is the network time.
	clockCount = 5

	// maxClockLead is how far ahead of this node's own clock an anchor clock still counts,
	// in milliseconds. Nothing else bounds what a producer signs.
	maxClockLead = 60_000

	// ratePeriod is the network time the rates cover, in milliseconds.
	ratePeriod = 10_000

	// rateSteps is the number of steps the rates are counted by.
	rateSteps = 100

	// finalCount is the number of final rounds the median time to final covers.
	finalCount = 100

	// catchUpLag is how far the last decided round may be below the highest stored one
	// before the node counts as catching up.
	catchUpLag = 50
)

// Status is the state of the network as this node sees it, after the last decided round.
type Status struct {
	consensus.PublishedState              // PublishedState is the shared state after that round
	Start                    uint64       // Start is the oldest round the window holds
	RoundsMilli              uint32       // RoundsMilli is the number of rounds decided per second, times 1,000
	ExecutedMilli            uint32       // ExecutedMilli is the number of transactions executed per second, times 1,000
	Rated                    bool         // Rated is false while the window has not seen enough network time for the rates
	CatchingUp               bool         // CatchingUp is true while the node decides rounds well behind those it stores
	Final                    int32        // Final is the median time to final of the last final rounds, in milliseconds, -1 when absent
	Curve                    []CurvePoint // Curve holds the last steps of network time, oldest first
}

// pulse measures the pace of the network. Only Decide writes it, under the window lock.
type pulse struct {
	clocks  []int64   // clocks are the last anchor clocks that count
	clock   int64     // clock is the network time in Unix milliseconds, 0 until enough anchors gave theirs
	since   int64     // since is the first network time known
	rates   *timeline // rates counts the last seconds in fine steps
	curve   *timeline // curve counts the last minutes
	finals  []int32   // finals are the last times to final, in the order they were measured
	highest uint64    // highest is the highest round stored, those the window ignores included
	status  Status    // status is what readers get
}

// newPulse returns a pulse that measured nothing.
func newPulse() pulse {
	return pulse{
		rates:  newTimeline(rateSteps, ratePeriod/rateSteps),
		curve:  newTimeline(curvePoints, curveStep),
		status: Status{Final: absent},
	}
}

// Status returns the state after the last decided round. Its curve must not be written.
func (w *Window) Status() Status {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.currentStatus()
}

// currentStatus is Status under the lock.
func (w *Window) currentStatus() Status {
	status := w.pulse.status
	status.Start = w.start

	return status
}

// beat measures one decided round, with the times to final of the rounds it made final.
// While the node catches up those times say how late it is, not how fast the network is.
func (p *pulse) beat(r *consensus.DecidedRound, executed uint32, finals []int32, now time.Time) {
	catchingUp := p.highest > r.Round+catchUpLag
	if catchingUp {
		finals = nil
	}

	if r.Committed {
		p.tick(r.Clock, now.UnixMilli())
	}

	if p.clock != 0 {
		refused := uint32(len(r.Txs)) - executed
		p.rates.add(p.clock, executed, refused, nil)
		p.curve.add(p.clock, executed, refused, finals)
	}

	p.finals = append(p.finals, finals...)
	p.finals = slices.Delete(p.finals, 0, max(len(p.finals)-finalCount, 0))
	p.publish(r.State, catchingUp)
}

// tick moves the network time to the median of the last anchor clocks. It never goes back,
// and it is not known before there are enough of them to outvote a wrong one.
func (p *pulse) tick(clock, now int64) {
	if clock <= 0 || clock > now+maxClockLead {
		return
	}

	p.clocks = append(p.clocks, clock)
	if len(p.clocks) < clockCount {
		return
	}

	p.clocks = slices.Delete(p.clocks, 0, len(p.clocks)-clockCount)
	p.clock = max(p.clock, median(p.clocks))
	if p.since == 0 {
		p.since = p.clock
	}
}

// publish computes the status readers get.
func (p *pulse) publish(state consensus.PublishedState, catchingUp bool) {
	status := Status{PublishedState: state, CatchingUp: catchingUp, Final: absent, Curve: p.curve.points()}

	if !catchingUp && len(p.finals) > 0 {
		status.Final = median(p.finals)
	}

	if p.clock-p.since >= ratePeriod {
		status.Rated = true
		status.RoundsMilli, status.ExecutedMilli = p.perSecond()
	}

	p.status = status
}

// perSecond returns the rates over the last period, times 1,000.
func (p *pulse) perSecond() (rounds, executed uint32) {
	for _, point := range p.rates.points() {
		rounds += point.Rounds
		executed += point.Executed
	}

	const perSecondMilli = 1_000 * 1_000 / ratePeriod

	return rounds * perSecondMilli, executed * perSecondMilli
}

// median returns the middle of values, which it leaves in their order. There is at least one.
func median[T int32 | int64](values []T) T {
	sorted := slices.Sorted(slices.Values(values))

	return sorted[len(sorted)/2]
}
