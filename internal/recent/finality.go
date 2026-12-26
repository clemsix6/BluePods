package recent

// finalize makes final, with a committed round, every round below it that was not. The
// round itself stays open: its anchor does not contain the other vertices of its own round.
func (w *Window) finalize(with uint64, at int64) {
	for round := max(w.unfinal, w.start); round < with; round++ {
		entry := w.at(round)
		entry.FinalWith, entry.FinalAt = with, at
	}

	w.unfinal = with
}
