package recent

import (
	"encoding/binary"
	"testing"

	"BluePods/internal/consensus"
)

// testStart is the clock of round 0 in the tests, in Unix milliseconds.
const testStart = int64(1_700_000_000_000)

// testStep is the time between two rounds in the tests, in milliseconds.
const testStep = 100

// testHash returns a distinct hash for each kind and number.
func testHash(kind byte, n uint64) consensus.Hash {
	var h consensus.Hash
	h[0] = kind
	binary.LittleEndian.PutUint64(h[8:], n)

	return h
}

// testVertex returns the vertex of a producer in a round, with a weight of 10 out of 40.
func testVertex(round uint64, producer uint64) consensus.StoredVertex {
	return consensus.StoredVertex{
		Hash:     testHash('v', round<<16|producer),
		Producer: testHash('p', producer),
		Round:    round,
		Txs:      1,
		Weight:   10,
		Total:    40,
		At:       testStart + int64(round)*testStep,
	}
}

// testTx returns a transaction every node executed, carried by a round.
func testTx(n uint64, vertexRound uint64) consensus.DecidedTx {
	return consensus.DecidedTx{
		Hash:        testHash('t', n),
		Vertex:      testHash('v', vertexRound<<16),
		VertexRound: vertexRound,
		Function:    "transfer",
		Outcome:     consensus.OutcomeSucceeded,
	}
}

// committed returns a round whose anchor was committed, with the transactions given.
func committed(round uint64, txs ...consensus.DecidedTx) *consensus.DecidedRound {
	clock := testStart + int64(round)*testStep

	return &consensus.DecidedRound{
		Round:     round,
		Committed: true,
		Clock:     clock,
		At:        clock + 2*testStep,
		Txs:       txs,
		State:     consensus.PublishedState{Round: round, Clock: clock},
	}
}

// skipped returns a round whose anchor was skipped.
func skipped(round uint64) *consensus.DecidedRound {
	r := committed(round)
	r.Committed, r.Clock = false, 0

	return r
}

// decideRange decides the rounds from first to last, each with its own number of transactions.
func decideRange(w *Window, first, last uint64, perRound int) {
	for round := first; round <= last; round++ {
		w.Decide(committed(round, roundTxs(round, perRound)...))
	}
}

// roundTxs returns the transactions decideRange gives a round.
func roundTxs(round uint64, count int) []consensus.DecidedTx {
	txs := make([]consensus.DecidedTx, count)
	for i := range txs {
		txs[i] = testTx(round<<16|uint64(i), round)
	}

	return txs
}

// newTestWindow returns a window with the default bounds, changed by edit.
func newTestWindow(edit func(*Config)) *Window {
	cfg := Defaults()
	if edit != nil {
		edit(&cfg)
	}

	return New(cfg)
}

// mustRound returns a round the window must hold.
func mustRound(t *testing.T, w *Window, number uint64) Round {
	t.Helper()

	round, ok := w.Round(number)
	if !ok {
		t.Fatalf("round %d: not held", number)
	}

	return round
}

// equal fails the test when two values differ.
func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Fatalf("%s: got %v, want %v", what, got, want)
	}
}
