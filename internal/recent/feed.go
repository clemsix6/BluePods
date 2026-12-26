package recent

import "math"

// Flush closes the announcement in progress, if anything happened. It is encoded outside the
// window lock.
func (w *Window) Flush() {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()

	w.mu.Lock()
	taken := w.takeDraft()
	w.mu.Unlock()

	w.closeDraft(taken)
}

// Snapshot closes the announcement in progress and returns the state it leads to. Both are
// taken in one hold of the lock: what happens next is in the next announcement.
func (w *Window) Snapshot() Snapshot {
	w.flushMu.Lock()
	defer w.flushMu.Unlock()

	w.mu.Lock()
	taken := w.takeDraft()
	given := w.series.given
	snapshot := Snapshot{
		Series:    w.series.id,
		Status:    w.currentStatus(),
		Rounds:    w.latestRounds(math.MaxUint64, snapshotRounds),
		Txs:       w.latestTransactions(Latest, snapshotTxs),
		Producers: given[:len(given):len(given)],
	}
	w.mu.Unlock()

	snapshot.Number = w.closeDraft(taken)

	return snapshot
}

// takeDraft replaces the announcement in progress, and reads the rounds it says changed. It
// returns nil when nothing happened: the draft then stays in progress, and is not to be read
// outside the lock.
func (w *Window) takeDraft() *draft {
	taken := w.draft
	if taken.empty() {
		return nil
	}

	w.draft = newDraft()
	for number := range taken.changed {
		if entry := w.at(number); entry != nil {
			round := entry.Round
			round.Vertices = nil
			taken.rounds = append(taken.rounds, round)
		}
	}

	return taken
}

// closeDraft numbers what was taken and returns the latest number given. The caller holds
// flushMu since it took the draft, which keeps numbers in order.
func (w *Window) closeDraft(taken *draft) uint64 {
	last := w.buffer.latest()
	if taken == nil {
		return last
	}

	if taken.overflow {
		w.buffer.skip()
	} else {
		w.buffer.add(w.cfg.Encode(taken.announcement(last + 1)))
	}

	return last + 1
}

// Series returns the series the numbers given now belong to.
func (w *Window) Series() uint64 {
	w.mu.RLock()
	defer w.mu.RUnlock()

	return w.series.id
}

// After returns the encoded announcements that follow a number, and the latest number given.
// It refuses a number that left the buffer or was never given: that reader needs a snapshot.
func (w *Window) After(number uint64) (messages [][]byte, last uint64, ok bool) {
	return w.buffer.after(number)
}

// Changed returns a channel closed at the next announcement. A reader takes it before it
// calls After, so that nothing falls between the two.
func (w *Window) Changed() <-chan struct{} {
	return w.buffer.wait()
}
