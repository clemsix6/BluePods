package recent

import (
	"math"
	"testing"
)

// TestVertices_ShareOneCopyOfTheirKey checks the keys through a renewed series, and that a
// key leaves with the last round that uses it.
func TestVertices_ShareOneCopyOfTheirKey(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	decideRange(w, 1, 1, 0)
	w.Stored(testVertex(1, 1))
	key := mustRound(t, w, 1).Vertices[0].Producer

	w.renewSeries()
	twin := testVertex(2, 1)
	twin.Hash = testHash('w', 2)
	w.Stored(testVertex(2, 1))
	w.Stored(twin)
	for _, v := range mustRound(t, w, 2).Vertices {
		equal(t, "copy of the key", v.Producer, key)
	}

	for round := uint64(2); round <= 100; round++ {
		w.Stored(testVertex(round, 1_000+round))
		decideRange(w, round, round, 0)
	}
	equal(t, "keys held", len(w.signers), 4)
	equal(t, "key held by a reader", *key, testHash('p', 1))
}

// TestVertices_ACorrectionNeverReachesAReader checks what a reader holds while a vertex is
// completed and others follow it.
func TestVertices_ACorrectionNeverReachesAReader(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 1, 0)

	unknown := testVertex(2, 1)
	unknown.At, unknown.Weight, unknown.Total = 0, 0, 0
	w.Stored(unknown)
	w.Stored(testVertex(2, 2))
	read := w.Rounds(math.MaxUint64, 1)[0]

	w.Stored(testVertex(2, 1))
	w.Stored(testVertex(2, 3))

	equal(t, "vertices read", len(read.Vertices), 2)
	equal(t, "arrival read", read.Vertices[0].At, 0)
	equal(t, "signed read", read.Signed, 10)

	after := mustRound(t, w, 2)
	equal(t, "vertices", len(after.Vertices), 3)
	equal(t, "arrival", after.Vertices[0].At, testVertex(2, 1).At)
	equal(t, "signed", after.Signed, 30)
}

// TestVertices_ManyOfOneRoundCountTheirMemory checks a round that outgrows the one before.
func TestVertices_ManyOfOneRoundCountTheirMemory(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 1, 0)
	w.Stored(testVertex(1, 1))
	for producer := range uint64(500) {
		w.Stored(testVertex(2, producer))
	}

	round := w.at(2)
	equal(t, "vertices", len(round.Vertices), 500)
	equal(t, "bytes", round.bytes, roundSize+cap(round.Vertices)*vertexSize)
	equal(t, "producers", len(w.signers), 500)
	equal(t, "producer", *round.Vertices[499].Producer, testHash('p', 499))
}
