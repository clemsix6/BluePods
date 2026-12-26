package recent

import (
	"testing"

	"BluePods/internal/consensus"
)

// TestFinality_AnAnchorDoesNotMakeItsOwnRoundFinal checks the definition of a final round.
func TestFinality_AnAnchorDoesNotMakeItsOwnRoundFinal(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 5, 0)

	equal(t, "round 4", mustRound(t, w, 4).FinalWith, 5)
	equal(t, "round 5", mustRound(t, w, 5).FinalWith, 0)
	equal(t, "time round 5 became final", mustRound(t, w, 5).FinalAt, 0)
	equal(t, "time round 4 became final", mustRound(t, w, 4).FinalAt, committed(5).At)
}

// TestFinality_ASkippedRoundBecomesFinalWithTheNextAnchor checks one skipped anchor.
func TestFinality_ASkippedRoundBecomesFinalWithTheNextAnchor(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 4, 0)
	w.Decide(skipped(5))

	equal(t, "round 4 after a skip", mustRound(t, w, 4).FinalWith, 0)
	equal(t, "state", mustRound(t, w, 5).State, RoundSkipped)
	equal(t, "clock", mustRound(t, w, 5).Clock, 0)

	decideRange(w, 6, 6, 0)
	equal(t, "round 5", mustRound(t, w, 5).FinalWith, 6)
	equal(t, "round 4", mustRound(t, w, 4).FinalWith, 6)
	equal(t, "round 6", mustRound(t, w, 6).State, RoundCommitted)
}

// TestFinality_SeveralSkippedInARow checks that all of them wait for the same anchor.
func TestFinality_SeveralSkippedInARow(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 4, 0)
	for round := uint64(5); round <= 7; round++ {
		w.Decide(skipped(round))
	}
	decideRange(w, 8, 8, 0)

	for round := uint64(4); round <= 7; round++ {
		equal(t, "final with", mustRound(t, w, round).FinalWith, 8)
	}
	equal(t, "round 3", mustRound(t, w, 3).FinalWith, 4)
	equal(t, "round 8", mustRound(t, w, 8).FinalWith, 0)
}

// TestFinality_SkippedRoundsMayLeaveTheWindow checks a run of skips longer than the window.
func TestFinality_SkippedRoundsMayLeaveTheWindow(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	decideRange(w, 1, 2, 0)
	for round := uint64(3); round <= 12; round++ {
		w.Decide(skipped(round))
	}
	decideRange(w, 13, 13, 0)

	equal(t, "start", w.Start(), 10)
	equal(t, "round 10", mustRound(t, w, 10).FinalWith, 13)
}

// TestFinality_MeasuresFromTheEarliestArrival checks what the median is made of.
func TestFinality_MeasuresFromTheEarliestArrival(t *testing.T) {
	w := newTestWindow(nil)
	w.Decide(committed(1))

	early, late, unknown := testVertex(1, 1), testVertex(1, 2), testVertex(1, 3)
	early.At, late.At, unknown.At = committed(2).At-700, committed(2).At-300, 0
	for _, v := range []consensus.StoredVertex{late, unknown, early} {
		w.Stored(v)
	}

	decideRange(w, 2, 4, 0)
	equal(t, "median", w.Status().Final, 700)
}
