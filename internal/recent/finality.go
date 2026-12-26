package recent

import "math"

// finalize makes final, with a committed round, every round below it that was not. The
// round itself stays open: its anchor does not contain the other vertices of its own round.
// It returns the times to final it could measure, in milliseconds. While the node catches up
// it measures none: they would say how late it is, not how fast the network is.
func (w *Window) finalize(with uint64, at int64, catchingUp bool) []int32 {
	var finals []int32

	for round := max(w.unfinal, w.start); round < with; round++ {
		entry := w.at(round)
		entry.FinalWith, entry.FinalAt = with, at
		w.draft.addRound(round)

		if catchingUp {
			continue
		}

		if entry.FinalAfter = entry.finalAfter(); entry.FinalAfter != 0 {
			finals = append(finals, int32(entry.FinalAfter))
		}
	}

	w.unfinal = with

	return finals
}

// finalAfter measures the time to final of a round that just became final, 0 when it cannot.
// A vertex whose arrival is unknown may have come first, so nothing is measured beside one,
// nor when the clock of this node went back in between.
func (e *roundEntry) finalAfter() int64 {
	if len(e.Vertices) == 0 {
		return 0
	}

	first := e.Vertices[0].At
	for i := range e.Vertices {
		first = min(first, e.Vertices[i].At)
	}

	if first == 0 || first > e.FinalAt {
		return 0
	}

	return min(max(e.FinalAt-first, 1), math.MaxInt32)
}
