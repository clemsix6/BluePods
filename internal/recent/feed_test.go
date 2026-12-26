package recent

import (
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"

	"BluePods/internal/consensus"
)

const (
	// feedSnapshots is the number of snapshots taken while the window moves.
	feedSnapshots = 100

	// feedRuns is how often the whole is played: a gap depends on the scheduling, and one run
	// may miss it.
	feedRuns = 12

	// feedRounds and feedProducers stay under what one announcement may hold in all, so that
	// no scheduling makes the window give up on one.
	feedRounds    = 200
	feedProducers = 15
)

// startWriters decides rounds, stores vertices and learns outcomes at once. They wait for the
// snapshots taken, so as to last as long as them.
func startWriters(w *Window, taken *atomic.Int64) *sync.WaitGroup {
	writers := &sync.WaitGroup{}
	each := func(write func(round uint64)) {
		writers.Go(func() {
			for round := uint64(2); round <= feedRounds; round++ {
				for taken.Load() < int64(round)*feedSnapshots/feedRounds-1 {
					runtime.Gosched()
				}
				write(round)
			}
		})
	}

	each(func(round uint64) {
		w.Decide(committed(round, testTx(2*round, round), entrusted(2*round+1, round-1)))
	})
	each(func(round uint64) {
		w.Learn(testHash('t', 2*(round-1)+1), consensus.OutcomeSucceeded, DoubtNone, nil)
	})
	for half := range uint64(2) {
		each(func(round uint64) {
			for producer := half; producer < feedProducers; producer += 2 {
				w.Stored(testVertex(round, producer))
				runtime.Gosched()
			}
		})
	}

	return writers
}

// TestAnnounce_SnapshotThenAnnouncementsHaveNoGapAndNothingTwice replays the announcements
// from snapshots taken while everything moves.
func TestAnnounce_SnapshotThenAnnouncementsHaveNoGapAndNothingTwice(t *testing.T) {
	for range feedRuns {
		playFeed(t)
	}
}

// playFeed takes snapshots while the window moves, then follows each of them.
func playFeed(t *testing.T) {
	t.Helper()

	w, j := newAnnouncing()
	decideRange(w, 1, 1, 0)

	var taken atomic.Int64
	writers := startWriters(w, &taken)

	var states []Snapshot
	for range feedSnapshots {
		states = append(states, w.Snapshot())
		taken.Add(1)
		w.Flush()
	}
	taken.Store(math.MaxInt64)
	writers.Wait()
	w.Flush()

	for _, s := range states {
		follow(t, w, j, s)
	}
}

// follow replays every announcement after a snapshot and compares the result with the window.
func follow(t *testing.T, w *Window, j *journal, s Snapshot) {
	t.Helper()

	reader := newReplica(t, s)
	for _, a := range j.said {
		if a.Number > s.Number {
			reader.apply(t, a)
		}
	}

	reader.matches(t, w)
}
