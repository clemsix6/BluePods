package recent

import "math"

// finalize makes final, with a committed round, every round below it that was not. The
// round itself stays open: its anchor does not contain the other vertices of its own round.
// It returns the times to final it could measure, in milliseconds.
func (w *Window) finalize(with uint64, at int64) []int32 {
	var finals []int32

	for round := max(w.unfinal, w.start); round < with; round++ {
		entry := w.at(round)
		entry.FinalWith, entry.FinalAt = with, at
		w.draft.addRound(round)

		if entry.firstAt != 0 && at >= entry.firstAt {
			finals = append(finals, int32(min(at-entry.firstAt, math.MaxInt32)))
		}
	}

	w.unfinal = with

	return finals
}
