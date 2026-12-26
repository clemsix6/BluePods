package recent

import (
	"slices"
	"time"

	"BluePods/internal/consensus"
)

// askAgainAfter is how long an outcome that stayed unknown is left alone before the holders
// may be asked again.
const askAgainAfter = 10 * time.Second

// awaitsHolders reports whether only holders can tell the outcome of a transaction.
func (t *Tx) awaitsHolders() bool {
	return t.Scope == consensus.ScopeHolders && t.Outcome == consensus.OutcomeUnknown
}

// Asking marks an unknown outcome as being asked, and reports whether the caller is to ask.
// It is false when the outcome is known, when nobody can tell it, or when it was asked too
// recently.
func (w *Window) Asking(hash consensus.Hash) bool {
	now := w.now().UnixMilli()

	w.mu.Lock()
	defer w.mu.Unlock()

	position, ok := w.index[hash]
	if !ok {
		return false
	}

	tx := *w.record(position)
	if !tx.awaitsHolders() || tx.AskReplication == 0 || tx.askedWithin(askAgainAfter, now) {
		return false
	}

	tx.Doubt, tx.askedAt = DoubtAsking, now
	w.replace(&tx)

	return true
}

// askedWithin reports whether the holders were asked less than a period before now. A clock
// set back since then does not hold the question.
func (t *Tx) askedWithin(period time.Duration, now int64) bool {
	since := now - t.askedAt

	return t.askedAt != 0 && since >= 0 && since < period.Milliseconds()
}

// Learn records what the holders said of an outcome this node does not know: the outcome and
// the holders that gave it, or why it stays unknown. It never replaces a known outcome.
func (w *Window) Learn(hash consensus.Hash, outcome consensus.Outcome, doubt Doubt, holders []consensus.Hash) {
	if outcome == consensus.OutcomeRefused {
		return // every node knows a refusal by itself, so no holder has one to tell
	}

	holders = slices.Clone(holders)

	w.mu.Lock()
	defer w.mu.Unlock()

	position, ok := w.index[hash]
	if !ok {
		return
	}

	tx := *w.record(position)
	if !tx.awaitsHolders() {
		return
	}

	tx.learn(outcome, doubt, holders)
	w.replace(&tx)
	w.draft.addOutcome(&tx)
	w.trim(w.decided)
}

// learn writes on a record not filed yet what the holders said.
func (t *Tx) learn(outcome consensus.Outcome, doubt Doubt, holders []consensus.Hash) {
	if outcome == consensus.OutcomeUnknown {
		t.Doubt = doubt
		return
	}

	t.Outcome, t.Doubt, t.Learned = outcome, DoubtNone, holders
	if outcome == consensus.OutcomeFailed {
		t.Reason = consensus.FailRevert // the only failure an execution has
	}
}

// replace files a record in the place of the one it corrects, which readers may still hold.
func (w *Window) replace(tx *Tx) {
	entry := w.at(tx.Position.Round)
	w.charge(entry, tx.size()-entry.decided[tx.Position.Index].size())
	entry.decided[tx.Position.Index] = tx
}
