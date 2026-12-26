package recent

import (
	"reflect"
	"testing"
	"time"

	"BluePods/internal/consensus"
)

// paced decides rounds with a vertex and one transaction each, on a clock the test moves.
type paced struct {
	w     *Window // w is the window under test
	round uint64  // round is the last round decided
	clock int64   // clock is the time of that round, for the network and for the node
}

// newPaced returns a driver whose node clock follows the network.
func newPaced() *paced {
	p := &paced{w: newTestWindow(nil), clock: testStart}
	p.w.now = func() time.Time { return time.UnixMilli(p.clock) }

	return p
}

// run decides count rounds, step milliseconds apart. Each one is final with the next.
func (p *paced) run(count int, step int64) {
	for range count {
		p.clock += step
		p.next(p.clock)
	}
}

// next decides one round whose anchor signed clock.
func (p *paced) next(clock int64) {
	p.round++

	vertex := testVertex(p.round, 1)
	vertex.At = p.clock
	p.w.Stored(vertex)

	r := committed(p.round, testTx(p.round, p.round))
	r.Clock, r.At = clock, p.clock
	p.w.Decide(r)
}

// TestStatus_NothingYetIsAbsentNotZero checks a node that just started.
func TestStatus_NothingYetIsAbsentNotZero(t *testing.T) {
	p := newPaced()
	status := p.w.Status()
	equal(t, "rated", status.Rated, false)
	equal(t, "final", status.Final, absent)
	equal(t, "curve", len(status.Curve), 0)

	p.run(20, 100)
	status = p.w.Status()
	equal(t, "rated after two seconds", status.Rated, false)
	equal(t, "rounds per second after two seconds", status.RoundsMilli, 0)
	equal(t, "last round", status.Round, 20)
	equal(t, "start", status.Start, 1)
}

// TestStatus_RatesAtASteadyPace checks the figures themselves.
func TestStatus_RatesAtASteadyPace(t *testing.T) {
	p := newPaced()
	p.run(300, 100)

	status := p.w.Status()
	equal(t, "rated", status.Rated, true)
	equal(t, "rounds per second", status.RoundsMilli, 10_000)
	equal(t, "executed per second", status.ExecutedMilli, 10_000)
	equal(t, "final", status.Final, 100)
}

// TestStatus_ALongStopIsAGapNotABurst checks a network that resumes.
func TestStatus_ALongStopIsAGapNotABurst(t *testing.T) {
	p := newPaced()
	p.run(300, 100)
	p.clock += time.Hour.Milliseconds()
	p.run(20, 100)

	status := p.w.Status()
	equal(t, "rated", status.Rated, true)
	if status.ExecutedMilli == 0 || status.ExecutedMilli > 2_000 {
		t.Fatalf("executed per second, times 1,000: got %d, want what 20 transactions give", status.ExecutedMilli)
	}

	equal(t, "points", len(status.Curve), curvePoints)
	for _, point := range status.Curve[:curvePoints-1] {
		equal(t, "rounds in the gap", point.Rounds, 0)
		equal(t, "median in the gap", point.Final, absent)
	}
	if last := status.Curve[curvePoints-1]; last.Rounds == 0 || last.Rounds > 20 {
		t.Fatalf("rounds after the gap: got %d", last.Rounds)
	}
}

// TestStatus_WrongClocksChangeNothing checks that producers far in the future do not count.
func TestStatus_WrongClocksChangeNothing(t *testing.T) {
	future := time.Date(3000, 1, 1, 0, 0, 0, 0, time.UTC).UnixMilli()

	run := func(wrong ...int) Status {
		p := newPaced()
		p.run(200, 200)
		for _, at := range wrong {
			for i := range 5 {
				p.clock += 200
				if i < at {
					p.next(future)
				} else {
					p.next(p.clock)
				}
			}
		}
		if len(wrong) == 0 {
			p.run(10, 200)
		}
		p.run(100, 200)

		return p.w.Status()
	}

	honest, lied := run(), run(1, 3)
	equal(t, "rated", lied.Rated, true)
	equal(t, "rounds per second", lied.RoundsMilli, honest.RoundsMilli)
	equal(t, "executed per second", lied.ExecutedMilli, honest.ExecutedMilli)
	equal(t, "points", len(lied.Curve), len(honest.Curve))
}

// TestStatus_AWrongClockAtTheStartIsOutvoted checks the first anchors after a restart.
func TestStatus_AWrongClockAtTheStartIsOutvoted(t *testing.T) {
	p := newPaced()
	p.clock += 100
	p.next(p.clock - time.Hour.Milliseconds())
	p.run(30, 100)

	status := p.w.Status()
	equal(t, "rated", status.Rated, false)
	if len(status.Curve) > 2 {
		t.Fatalf("points: got %d, the window saw three seconds", len(status.Curve))
	}
}

// TestStatus_CatchingUpHasNoMedian checks a node behind the network, whose vertices are too
// far ahead for the window.
func TestStatus_CatchingUpHasNoMedian(t *testing.T) {
	p := newPaced()
	p.run(100, 100)
	equal(t, "final", p.w.Status().Final, 100)

	p.w.Stored(testVertex(p.round+maxAhead+10, 1))
	p.run(1, 100)
	equal(t, "catching up", p.w.Status().CatchingUp, true)
	equal(t, "final while catching up", p.w.Status().Final, absent)
	equal(t, "time to final while catching up", mustRound(t, p.w, p.round-1).FinalAfter, 0)

	p.run(maxAhead, 100)
	equal(t, "catching up once there", p.w.Status().CatchingUp, false)
	equal(t, "final once there", p.w.Status().Final, 100)
}

// TestStatus_ReadIsNotChangedByWhatFollows checks that a curve read stays as it was.
func TestStatus_ReadIsNotChangedByWhatFollows(t *testing.T) {
	p := newPaced()
	p.run(300, 1_000)
	read := p.w.Status()
	copied := append([]CurvePoint(nil), read.Curve...)
	p.run(300, 1_000)

	if !reflect.DeepEqual(read.Curve, copied) {
		t.Fatal("the curve read has changed")
	}
}

// TestStatus_CountsRefusalsApart checks the two counts of a point.
func TestStatus_CountsRefusalsApart(t *testing.T) {
	p := newPaced()
	p.run(5, 100)

	refused := testTx(1_000, 6)
	refused.Outcome = consensus.OutcomeRefused
	r := committed(6, testTx(1_001, 6), refused)
	r.Clock = p.clock + 100
	p.w.Decide(r)

	curve := p.w.Status().Curve
	point := curve[len(curve)-1]
	equal(t, "executed", point.Executed, 2)
	equal(t, "refused", point.Refused, 1)
}

// TestCurve_FifteenMinutesAtAnyPace checks that the pace does not change the reach.
func TestCurve_FifteenMinutesAtAnyPace(t *testing.T) {
	for _, step := range []int64{500, 50} {
		p := newPaced()
		p.run(int(20*time.Minute.Milliseconds()/step), step)

		curve := p.w.Status().Curve
		equal(t, "points", len(curve), curvePoints)
		equal(t, "time covered", curve[len(curve)-1].At-curve[0].At, (curvePoints-1)*curveStep)
		equal(t, "rounds of a full point", int64(curve[10].Rounds), curveStep/step)
		equal(t, "median of a full point", int64(curve[10].Final), step)
	}
}
