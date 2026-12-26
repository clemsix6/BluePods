package recent

import (
	"testing"

	"BluePods/internal/consensus"
)

// refuse decides a round that only refuses a copy.
func refuse(w *Window, round uint64, hash consensus.Hash, reason consensus.FailReason) {
	r := committed(round)
	r.Refused = []consensus.RefusedCopy{{Hash: hash, Reason: reason}}
	w.Decide(r)
}

// TestSubmissions_ARefusedCopyLeavesItPendingWithTheReason checks a forged copy, then the
// genuine transaction.
func TestSubmissions_ARefusedCopyLeavesItPendingWithTheReason(t *testing.T) {
	w := newTestWindow(nil)
	genuine := testTx(1, 2)
	w.Submit(genuine.Hash)

	reason, ok := w.Pending(genuine.Hash)
	equal(t, "pending", ok, true)
	equal(t, "reason", reason, consensus.FailNone)

	refuse(w, 1, genuine.Hash, consensus.FailAuth)
	w.Submit(genuine.Hash)
	reason, ok = w.Pending(genuine.Hash)
	equal(t, "pending after the copy", ok, true)
	equal(t, "reason after the copy", reason, consensus.FailAuth)

	w.Decide(committed(2, genuine))
	_, ok = w.Pending(genuine.Hash)
	equal(t, "pending once decided", ok, false)

	tx, _ := w.Transaction(genuine.Hash)
	equal(t, "outcome", tx.Outcome, consensus.OutcomeSucceeded)
	equal(t, "reason of the genuine one", tx.Reason, consensus.FailNone)
}

// TestSubmissions_ARefusedCopyOfAnUnknownHashLeavesNoTrace checks that bad copies take no memory.
func TestSubmissions_ARefusedCopyOfAnUnknownHashLeavesNoTrace(t *testing.T) {
	w := newTestWindow(nil)
	hash := testHash('t', 1)
	refuse(w, 1, hash, consensus.FailAuth)

	_, pending := w.Pending(hash)
	_, decided := w.Transaction(hash)
	equal(t, "pending", pending, false)
	equal(t, "decided", decided, false)
	equal(t, "refused in the round", mustRound(t, w, 1).Refused, 0)
}

// TestSubmissions_ARefusedCopyNeverTouchesADecidedOne checks copies sent after a success,
// and one in the same round.
func TestSubmissions_ARefusedCopyNeverTouchesADecidedOne(t *testing.T) {
	w := newTestWindow(nil)
	first := committed(1, testTx(1, 1))
	hash := first.Txs[0].Hash
	first.Refused = []consensus.RefusedCopy{{Hash: hash, Reason: consensus.FailAuth}}
	w.Submit(hash)
	w.Decide(first)

	refuse(w, 2, hash, consensus.FailExpired)
	w.Submit(hash)
	refuse(w, 3, hash, consensus.FailAuth)

	tx, ok := w.Transaction(hash)
	equal(t, "decided", ok, true)
	equal(t, "outcome", tx.Outcome, consensus.OutcomeSucceeded)
	equal(t, "reason", tx.Reason, consensus.FailNone)

	_, pending := w.Pending(hash)
	equal(t, "pending", pending, false)
}

// TestSubmissions_ARepeatedOneIsNoLongerPending checks a transaction decided before the window.
func TestSubmissions_ARepeatedOneIsNoLongerPending(t *testing.T) {
	w := newTestWindow(nil)
	hash := testHash('t', 1)
	w.Submit(hash)

	r := committed(1)
	r.Repeated = []consensus.Hash{hash}
	w.Decide(r)

	_, pending := w.Pending(hash)
	equal(t, "pending", pending, false)
	equal(t, "held", w.pending.order.Len(), 0)
}

// TestSubmissions_TheOldestLeavesPastTheLimit checks the bound, which costs the window nothing.
func TestSubmissions_TheOldestLeavesPastTheLimit(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Submissions = 3 })
	decideRange(w, 1, 5, 1)
	bytes := w.bytes

	for n := uint64(100); n < 105; n++ {
		w.Submit(testHash('t', n))
		w.Submit(testHash('t', n))
	}

	for n := uint64(100); n < 105; n++ {
		_, pending := w.Pending(testHash('t', n))
		equal(t, "pending", pending, n >= 102)
	}

	equal(t, "found by hash", len(w.pending.byHash), 3)
	equal(t, "start", w.Start(), 1)
	equal(t, "bytes", w.bytes, bytes)
}
