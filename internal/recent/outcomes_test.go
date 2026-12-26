package recent

import (
	"sync"
	"testing"
	"time"

	"BluePods/internal/consensus"
)

// entrusted returns a transaction only the holders of an object execute.
func entrusted(n, vertexRound uint64) consensus.DecidedTx {
	tx := testTx(n, vertexRound)
	tx.Scope, tx.Outcome = consensus.ScopeHolders, consensus.OutcomeUnknown
	tx.AskObject, tx.AskReplication = testHash('o', n), 10

	return tx
}

// mustTx returns a transaction the window must hold.
func mustTx(t *testing.T, w *Window, hash consensus.Hash) *Tx {
	t.Helper()

	tx, ok := w.Transaction(hash)
	if !ok {
		t.Fatalf("transaction %x: not held", hash)
	}

	return tx
}

// TestOutcomes_LearnedOnceAndNeverReplaced checks which outcomes may be learned.
func TestOutcomes_LearnedOnceAndNeverReplaced(t *testing.T) {
	w := newTestWindow(nil)
	known, unknown := testTx(1, 1), entrusted(2, 1)
	w.Decide(committed(1, known, unknown))
	holders := []consensus.Hash{testHash('p', 1), testHash('p', 2)}
	before := w.bytes

	w.Learn(known.Hash, consensus.OutcomeFailed, DoubtNone, holders)
	equal(t, "known outcome", mustTx(t, w, known.Hash).Outcome, consensus.OutcomeSucceeded)

	w.Learn(unknown.Hash, consensus.OutcomeRefused, DoubtNone, holders)
	equal(t, "refusal told", mustTx(t, w, unknown.Hash).Outcome, consensus.OutcomeUnknown)

	w.Learn(unknown.Hash, consensus.OutcomeUnknown, DoubtDisagree, holders)
	equal(t, "doubt", mustTx(t, w, unknown.Hash).Doubt, DoubtDisagree)
	equal(t, "holders of a doubt", len(mustTx(t, w, unknown.Hash).Learned), 0)

	w.Learn(unknown.Hash, consensus.OutcomeFailed, DoubtTooFew, holders)
	w.Learn(unknown.Hash, consensus.OutcomeSucceeded, DoubtNone, holders[:1])
	holders[0] = consensus.Hash{}

	tx := mustTx(t, w, unknown.Hash)
	equal(t, "learned", tx.Outcome, consensus.OutcomeFailed)
	equal(t, "reason", tx.Reason, consensus.FailRevert)
	equal(t, "doubt once learned", tx.Doubt, DoubtNone)
	equal(t, "holders", len(tx.Learned), 2)
	equal(t, "first holder", tx.Learned[0], testHash('p', 1))
	equal(t, "bytes counted", w.bytes-before, 2*len(consensus.Hash{}))
	equal(t, "listed", w.Transactions(Latest, 1)[0], tx)
	equal(t, "listed by round", w.RoundTransactions(1, Latest, 1)[0], tx)

	w.dropBefore(2)
	equal(t, "bytes once dropped", w.bytes, 0)
}

// TestOutcomes_AskedAgainAfterTenSecondsOnly checks how often a question may be put.
func TestOutcomes_AskedAgainAfterTenSecondsOnly(t *testing.T) {
	w := newTestWindow(nil)
	clock := time.UnixMilli(testStart)
	w.now = func() time.Time { return clock }

	tx := entrusted(1, 1)
	w.Decide(committed(1, tx, testTx(2, 1)))

	equal(t, "first", w.Asking(tx.Hash), true)
	equal(t, "doubt", mustTx(t, w, tx.Hash).Doubt, DoubtAsking)

	w.Learn(tx.Hash, consensus.OutcomeUnknown, DoubtTooFew, nil)
	clock = clock.Add(askAgainAfter - time.Millisecond)
	equal(t, "too early", w.Asking(tx.Hash), false)
	equal(t, "doubt kept", mustTx(t, w, tx.Hash).Doubt, DoubtTooFew)

	clock = clock.Add(time.Millisecond)
	equal(t, "ten seconds later", w.Asking(tx.Hash), true)

	clock = clock.Add(-time.Hour)
	equal(t, "on a clock set back", w.Asking(tx.Hash), true)

	w.Learn(tx.Hash, consensus.OutcomeSucceeded, DoubtNone, nil)
	clock = clock.Add(time.Hour)
	equal(t, "once learned", w.Asking(tx.Hash), false)
	equal(t, "known by every node", w.Asking(testHash('t', 2)), false)
	equal(t, "never seen", w.Asking(testHash('t', 3)), false)
}

// TestOutcomes_NobodyToAskIsNotKnown checks a call that names no object to ask about.
func TestOutcomes_NobodyToAskIsNotKnown(t *testing.T) {
	w := newTestWindow(nil)
	tx := entrusted(1, 1)
	tx.AskObject, tx.AskReplication = consensus.Hash{}, 0
	w.Decide(committed(1, tx))

	equal(t, "asking", w.Asking(tx.Hash), false)
	held := mustTx(t, w, tx.Hash)
	equal(t, "outcome", held.Outcome, consensus.OutcomeUnknown)
	equal(t, "doubt", held.Doubt, DoubtTooFew)
}

// TestOutcomes_AReaderHoldingTheOldRecordSeesNoChange checks it under the race detector.
func TestOutcomes_AReaderHoldingTheOldRecordSeesNoChange(t *testing.T) {
	w := newTestWindow(nil)
	tx := entrusted(1, 1)
	w.Decide(committed(1, tx))

	page := w.Transactions(Latest, 1)
	stop := make(chan struct{})

	var reader sync.WaitGroup
	reader.Go(func() {
		for {
			if page[0].Outcome != consensus.OutcomeUnknown || page[0].Doubt != DoubtNone {
				t.Error("the record read has changed")
				return
			}

			select {
			case <-stop:
				return
			default:
			}
		}
	})

	w.Asking(tx.Hash)
	w.Learn(tx.Hash, consensus.OutcomeSucceeded, DoubtNone, nil)
	close(stop)
	reader.Wait()

	equal(t, "outcome", mustTx(t, w, tx.Hash).Outcome, consensus.OutcomeSucceeded)
}
