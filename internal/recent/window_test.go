package recent

import (
	"math"
	"reflect"
	"testing"

	"BluePods/internal/consensus"
)

// TestWindow_DropsTheOldestRoundPastTheRoundLimit checks the bound on rounds alone.
func TestWindow_DropsTheOldestRoundPastTheRoundLimit(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	decideRange(w, 1, 6, 1)

	equal(t, "start", w.Start(), 3)
	equal(t, "rounds", len(w.Rounds(math.MaxUint64, 10)), 4)
}

// TestWindow_DropsTheOldestRoundPastTheByteLimit checks the bound on memory alone.
func TestWindow_DropsTheOldestRoundPastTheByteLimit(t *testing.T) {
	limit := 10 * (txSize + indexSize + roundSize)
	w := newTestWindow(func(c *Config) { c.Bytes = limit })
	decideRange(w, 1, 50, 1)

	if start := w.Start(); start < 39 || start > 43 {
		t.Fatalf("start: got %d, want about 41", start)
	}

	if w.bytes > limit {
		t.Fatalf("bytes: got %d, over %d", w.bytes, limit)
	}

	mustRound(t, w, 50)
}

// TestWindow_ByteLimitWinsWhenBothAreReached checks that neither bound hides the other.
func TestWindow_ByteLimitWinsWhenBothAreReached(t *testing.T) {
	limit := 10 * (txSize + indexSize + roundSize)
	w := newTestWindow(func(c *Config) { c.Bytes, c.Rounds = limit, 20 })
	decideRange(w, 1, 50, 1)

	if held := 50 - w.Start() + 1; held > 11 {
		t.Fatalf("held %d rounds, more than the bytes allow", held)
	}
}

// TestWindow_ARoundTooBigLeavesTheWindowEmpty checks that memory stays bounded whatever one
// round holds, and that the next round is filed as usual.
func TestWindow_ARoundTooBigLeavesTheWindowEmpty(t *testing.T) {
	limit := 10 * (txSize + indexSize + roundSize)
	w := newTestWindow(func(c *Config) { c.Bytes = limit })
	decideRange(w, 1, 3, 1)
	decideRange(w, 4, 4, 40)

	equal(t, "bytes", w.bytes, 0)
	equal(t, "start", w.Start(), 5)
	equal(t, "transactions", len(w.Transactions(Latest, 10)), 0)

	for producer := range uint64(200) {
		w.Stored(testVertex(6, producer))
	}
	if w.bytes > limit+limit/2 {
		t.Fatalf("bytes: got %d, far over %d", w.bytes, limit)
	}

	w = newTestWindow(func(c *Config) { c.Bytes = limit })
	decideRange(w, 4, 4, 40)
	decideRange(w, 5, 5, 1)
	equal(t, "transactions after it", len(w.Transactions(Latest, 10)), 1)
}

// TestWindow_ADroppedRoundTakesItsTransactions checks that nothing outlives its round.
func TestWindow_ADroppedRoundTakesItsTransactions(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	set := consensus.NewValidatorSet([]consensus.Hash{testHash('p', 1)})

	for round := uint64(1); round <= 6; round++ {
		r := committed(round, roundTxs(round, 2)...)
		r.Epoch, r.Holders = round/3, set
		r.Vertices = []consensus.StoredVertex{testVertex(round, round)}
		w.Decide(r)
	}

	if _, ok := w.Transaction(testHash('t', 2<<16)); ok {
		t.Fatal("a transaction of round 2 is still found")
	}

	equal(t, "transactions of round 2", len(w.RoundTransactions(2, Latest, 10)), 0)
	equal(t, "transactions", len(w.Transactions(Latest, 100)), 8)
	equal(t, "index", len(w.index), 8)
	equal(t, "producers", len(w.signers), 4)

	if w.HoldersAt(0) != nil || w.HoldersAt(1) != set {
		t.Fatal("holders: want those of the epochs held, and no other")
	}

	w.dropBefore(7)
	equal(t, "bytes of nothing", w.bytes, 0)
}

// TestWindow_DroppingCostsWhatIsDropped checks that a drop never goes over what stays.
func TestWindow_DroppingCostsWhatIsDropped(t *testing.T) {
	cost := func(rounds int) uint64 {
		w := newTestWindow(func(c *Config) { c.Rounds = rounds })
		decideRange(w, 1, 1, 3)
		for round := uint64(1); round <= uint64(rounds); round++ {
			w.Stored(testVertex(round, 1))
			decideRange(w, round, round, 3)
		}
		before := w.visited
		decideRange(w, uint64(rounds)+1, uint64(rounds)+1, 3)

		return w.visited - before
	}

	few, many := cost(100), cost(9_000)
	equal(t, "records read by a drop", many, few)
	equal(t, "records read by a drop", few, 5)
}

// TestWindow_StartsAtTheOldestVertex checks that the window is never older than the vertices.
func TestWindow_StartsAtTheOldestVertex(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 59, 1)

	r := committed(60)
	r.State.OldestRound = 50
	w.Decide(r)

	equal(t, "start", w.Start(), 50)
}

// TestWindow_StartsAtTheFirstDecidedRound checks what a node that just restarted holds.
func TestWindow_StartsAtTheFirstDecidedRound(t *testing.T) {
	w := newTestWindow(nil)
	r := committed(100, testTx(1, 98), testTx(2, 99))
	r.Vertices = []consensus.StoredVertex{testVertex(98, 1), testVertex(99, 1), testVertex(100, 1)}
	w.Decide(r)
	w.Stored(testVertex(99, 2))

	equal(t, "start", w.Start(), 100)
	equal(t, "rounds", len(w.Rounds(math.MaxUint64, 10)), 1)

	if _, ok := w.Round(99); ok {
		t.Fatal("round 99 is held")
	}

	txs := w.Transactions(Latest, 10)
	equal(t, "transactions", len(txs), 2)
	equal(t, "vertex round", txs[0].VertexRound, 99)
}

// TestWindow_StartsAgainAfterAGap checks that rounds never decided here are not made up.
func TestWindow_StartsAgainAfterAGap(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 10, 1)
	w.Stored(testVertex(21, 1))
	decideRange(w, 20, 20, 1)

	equal(t, "start", w.Start(), 20)
	equal(t, "rounds", len(w.Rounds(math.MaxUint64, 100)), 2)
	equal(t, "transactions", len(w.Transactions(Latest, 100)), 1)
}

// TestWindow_ARoundDecidedTwiceIsFiledOnce checks that a repeated message changes nothing.
func TestWindow_ARoundDecidedTwiceIsFiledOnce(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 5, 1)
	decideRange(w, 4, 5, 1)

	equal(t, "transactions", len(w.Transactions(Latest, 100)), 5)
	equal(t, "executed", mustRound(t, w, 5).Executed, 1)
}

// TestWindow_AVertexFarAheadIsIgnored checks that vertices far ahead take no place.
func TestWindow_AVertexFarAheadIsIgnored(t *testing.T) {
	w := newTestWindow(nil)
	w.Stored(testVertex(1, 1))
	equal(t, "rounds before the first decision", len(w.Rounds(math.MaxUint64, 10)), 0)

	decideRange(w, 1, 1, 0)
	w.Stored(testVertex(1+maxAhead, 1))
	w.Stored(testVertex(2+maxAhead, 1))

	mustRound(t, w, 1+maxAhead)
	if _, ok := w.Round(2 + maxAhead); ok {
		t.Fatal("a vertex too far ahead is held")
	}
}

// TestWindow_AVertexAheadNeverDropsTheLastDecidedRound checks it with a very short window.
func TestWindow_AVertexAheadNeverDropsTheLastDecidedRound(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	decideRange(w, 1, 6, 1)
	w.Stored(testVertex(9, 1))
	w.Stored(testVertex(10, 1))

	equal(t, "start", w.Start(), 6)
	mustRound(t, w, 9)
}

// TestWindow_ALateVertexJoinsAFinalRound checks what may still change in a final round.
func TestWindow_ALateVertexJoinsAFinalRound(t *testing.T) {
	w := newTestWindow(nil)
	first := committed(1, testTx(1, 1))
	first.Vertices = []consensus.StoredVertex{testVertex(1, 1)}
	w.Decide(first)
	decideRange(w, 2, 3, 0)

	before := mustRound(t, w, 1)
	equal(t, "final with", before.FinalWith, 2)

	w.Stored(testVertex(1, 2))
	refused := testTx(3, 1)
	refused.Outcome = consensus.OutcomeRefused
	w.Decide(committed(4, testTx(2, 1), refused))

	after := mustRound(t, w, 1)
	equal(t, "signed", after.Signed, before.Signed+10)
	equal(t, "executed", after.Executed, 2)
	equal(t, "refused", after.Refused, 1)
	equal(t, "final with", after.FinalWith, before.FinalWith)
	equal(t, "final at", after.FinalAt, before.FinalAt)
	equal(t, "vertices read before", len(before.Vertices), 1)
	equal(t, "transactions of the round", len(w.RoundTransactions(1, Latest, 10)), 3)
}

// TestWindow_TwoVerticesOfOneProducerCountOnce checks weight and presence, also once dropped.
func TestWindow_TwoVerticesOfOneProducerCountOnce(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 4 })
	decideRange(w, 1, 1, 0)

	twin := testVertex(1, 1)
	twin.Hash = testHash('v', 99)
	w.Stored(testVertex(1, 1))
	w.Stored(twin)
	w.Stored(testVertex(2, 1))

	round := mustRound(t, w, 1)
	equal(t, "signed", round.Signed, 10)
	equal(t, "vertices", len(round.Vertices), 2)

	decideRange(w, 2, 2, 0)
	equal(t, "presence", w.Presence(testHash('p', 1)), Presence{First: 1, Last: 2, Signed: 2})

	decideRange(w, 3, 5, 0)
	equal(t, "presence once the round is dropped", w.Presence(testHash('p', 1)), Presence{First: 2, Last: 2, Signed: 1})
}

// TestWindow_StoredAndDecidedInEitherOrder checks that the second one completes the first.
func TestWindow_StoredAndDecidedInEitherOrder(t *testing.T) {
	stored := testVertex(2, 1)
	stored.Weight, stored.Total = 0, 0
	named := testVertex(2, 1)
	named.At = 0

	r := committed(2)
	r.Vertices = []consensus.StoredVertex{named}

	storedFirst, decidedFirst := newTestWindow(nil), newTestWindow(nil)
	decideRange(storedFirst, 1, 1, 0)
	decideRange(decidedFirst, 1, 1, 0)

	storedFirst.Stored(stored)
	storedFirst.Decide(r)
	decidedFirst.Decide(r)
	held := mustRound(t, decidedFirst, 2)
	decidedFirst.Stored(stored)

	got, other := mustRound(t, storedFirst, 2), mustRound(t, decidedFirst, 2)
	if !reflect.DeepEqual(got, other) {
		t.Fatalf("stored first: %+v\ndecided first: %+v", got, other)
	}

	want := testVertex(2, 1)
	equal(t, "vertex", got.Vertices[0].Hash, want.Hash)
	equal(t, "producer", *got.Vertices[0].Producer, want.Producer)
	equal(t, "arrival", got.Vertices[0].At, want.At)
	equal(t, "transactions", got.Vertices[0].Txs, want.Txs)
	equal(t, "signed", got.Signed, 10)
	equal(t, "arrival read before the correction", held.Vertices[0].At, 0)
}

// TestWindow_KeepsNothingOfTheMessage checks that a record does not share the memory of the
// message it was made from.
func TestWindow_KeepsNothingOfTheMessage(t *testing.T) {
	message := []byte("arguments and a whole vertex")
	tx := testTx(1, 1)
	tx.Args = message[:9]

	w := newTestWindow(nil)
	w.Decide(committed(1, tx))
	message[0] = 'X'

	held, _ := w.Transaction(tx.Hash)
	equal(t, "arguments", string(held.Args), "arguments")
}

// TestWindow_ListsLatestFirstAndResumes checks that pages joined give everything once.
func TestWindow_ListsLatestFirstAndResumes(t *testing.T) {
	w := newTestWindow(nil)
	for round := uint64(1); round <= 20; round++ {
		w.Decide(committed(round, roundTxs(round, int(round%4))...))
	}

	var joined []*Tx
	for before := Latest; ; {
		page := w.Transactions(before, 3)
		if len(page) == 0 {
			break
		}
		joined = append(joined, page...)
		before = page[len(page)-1].Position
	}

	equal(t, "transactions", len(joined), 30)
	for i := 1; i < len(joined); i++ {
		if joined[i].Position.compare(joined[i-1].Position) >= 0 {
			t.Fatalf("position %v follows %v", joined[i].Position, joined[i-1].Position)
		}
	}

	checkRoundPages(t, w, 20)
	page := w.RoundTransactions(19, Position{Round: 19, Index: 2}, 10)
	equal(t, "rest of round 19", len(page), 2)
	equal(t, "first of the rest", page[0].Position, Position{Round: 19, Index: 1})
}

// checkRoundPages reads every round by pages of three.
func checkRoundPages(t *testing.T, w *Window, want uint64) {
	t.Helper()

	next := want
	for before := uint64(math.MaxUint64); ; {
		page := w.Rounds(before, 3)
		if len(page) == 0 {
			break
		}
		for _, round := range page {
			equal(t, "round", round.Number, next)
			next--
		}
		before = page[len(page)-1].Number
	}

	equal(t, "rounds left", next, 0)
}

// TestWindow_EmptyAnswersNothing checks every answer before the first decision.
func TestWindow_EmptyAnswersNothing(t *testing.T) {
	w := newTestWindow(nil)

	equal(t, "start", w.Start(), 0)
	equal(t, "rounds", len(w.Rounds(math.MaxUint64, 10)), 0)
	equal(t, "transactions", len(w.Transactions(Latest, 10)), 0)
	equal(t, "transactions of a round", len(w.RoundTransactions(0, Latest, 10)), 0)

	if _, ok := w.Transaction(testHash('t', 1)); ok {
		t.Fatal("a transaction is found")
	}

	equal(t, "presence", w.Presence(testHash('p', 1)), Presence{})

	if w.HoldersAt(0) != nil {
		t.Fatal("holders are found")
	}
}
