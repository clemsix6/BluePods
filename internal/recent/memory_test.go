package recent

import (
	"math"
	"runtime"
	"testing"

	"BluePods/internal/consensus"
)

// heapInUse returns the memory in use once nothing is left to collect.
func heapInUse() int {
	runtime.GC()
	runtime.GC()

	var stats runtime.MemStats
	runtime.ReadMemStats(&stats)

	return int(stats.HeapAlloc)
}

// loadedRound returns a round whose transactions carry the extracts of an ordinary call.
func loadedRound(round uint64, txs int) *consensus.DecidedRound {
	r := committed(round, roundTxs(round, txs)...)
	for i := range r.Txs {
		r.Txs[i].Args = make([]byte, 48)
		r.Txs[i].Operations = make([]byte, 2)
	}

	return r
}

// TestWindow_CountsItsMemoryRight compares the memory counted with the memory taken, at the
// byte limit and after enough rounds for the oldest ones to have left several times.
func TestWindow_CountsItsMemoryRight(t *testing.T) {
	for _, c := range []struct {
		name     string // name says what fills the window
		txs      int    // txs is the number of transactions of a round
		vertices uint64 // vertices is the number of vertices of a round
	}{{"transactions", 100, 0}, {"transactions and vertices", 50, 100}, {"vertices", 0, 100}} {
		t.Run(c.name, func(t *testing.T) {
			before := heapInUse()
			w := New(Defaults())

			told := 0
			for round := uint64(1); told < 3*defaultBytes; round++ {
				for producer := range c.vertices {
					w.Stored(testVertex(round, producer))
				}
				w.Decide(loadedRound(round, c.txs))
				told += c.txs*(txSize+indexSize) + int(c.vertices)*vertexSize
			}

			taken := heapInUse() - before
			ratio := float64(taken) / float64(w.bytes)
			t.Logf("%d rounds and %d transactions held, %d bytes counted, %d taken, ratio %.2f",
				len(w.Rounds(math.MaxUint64, math.MaxInt)), len(w.index), w.bytes, taken, ratio)

			if w.bytes > defaultBytes || w.bytes < defaultBytes*9/10 {
				t.Fatalf("bytes counted: got %d, want nearly %d", w.bytes, defaultBytes)
			}
			if ratio < 0.75 || ratio > 1.25 {
				t.Fatalf("the memory taken is %.2f times the memory counted", ratio)
			}
			runtime.KeepAlive(w)
		})
	}
}
