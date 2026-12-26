package recent

import (
	"math"
	"sync"
	"sync/atomic"
	"testing"

	"BluePods/internal/consensus"
)

// TestWindow_ReadersBesideAWriter reads everything while the window moves, and changes what
// readers may hold. The race detector does the checking.
func TestWindow_ReadersBesideAWriter(t *testing.T) {
	const readers, rounds, held = 16, 400, 50

	w := newTestWindow(func(c *Config) {
		c.Rounds, c.Submissions = held, 20
		c.Buffer = 2_000
		c.Encode = (&journal{bytes: 100}).encode
	})

	var done atomic.Bool
	var reading sync.WaitGroup
	for range readers {
		reading.Go(func() {
			for !done.Load() {
				readEverything(w)
			}
		})
	}

	for round := uint64(1); round <= rounds; round++ {
		stirRound(w, round)
	}
	done.Store(true)
	reading.Wait()

	equal(t, "start below the vertices of the round ahead", w.Start(), rounds+2-held)
}

// stirRound makes everything happen that a round may bring, a late vertex and one ahead included.
func stirRound(w *Window, round uint64) {
	r := committed(round, testTx(2*round, round), entrusted(2*round+1, round))
	r.Holders, r.Epoch = consensus.NewValidatorSet(nil), round/10
	r.Refused = []consensus.RefusedCopy{{Hash: testHash('t', 2*round+3), Reason: consensus.FailAuth}}

	early := testVertex(round, 1)
	early.At, early.Weight = 0, 0
	r.Vertices = []consensus.StoredVertex{early}

	w.Submit(testHash('t', 2*round+3))
	w.Decide(r)
	w.Stored(testVertex(round, 1))
	w.Stored(testVertex(round+1, 2))
	w.Stored(testVertex(round-min(round, 3), 3))
	w.Learn(testHash('t', 2*round+1), consensus.OutcomeSucceeded, DoubtNone, []consensus.Hash{testHash('p', 1)})

	if round%3 == 0 {
		w.Flush()
	}
}

// readEverything asks each question once and reads the answers whole.
func readEverything(w *Window) {
	var bytes int

	snapshot := w.Snapshot()
	for _, round := range append(w.Rounds(math.MaxUint64, 64), snapshot.Rounds...) {
		for _, v := range round.Vertices {
			bytes += int(v.Txs) + int(v.Producer[0]) + int(v.Hash[0])
		}
	}

	for _, tx := range append(w.Transactions(Latest, 100), snapshot.Txs...) {
		bytes += len(tx.Args) + len(tx.Learned) + int(tx.Doubt)
		w.Asking(tx.Hash)
		w.Transaction(tx.Hash)
		w.Pending(tx.Hash)
		w.RoundTransactions(tx.VertexRound, Latest, 100)
		w.HoldersAt(tx.VertexRound / 10)
	}

	for _, producer := range snapshot.Producers {
		w.Presence(producer.Key)
	}

	w.Round(w.Start())
	w.Status()
	w.Series()
	w.Changed()
	w.After(snapshot.Number)
}
