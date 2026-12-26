package recent

import (
	"reflect"
	"slices"
	"testing"

	"BluePods/internal/consensus"
)

// TestAnnounce_NothingHappenedAnnouncesNothing checks that silence takes no number.
func TestAnnounce_NothingHappenedAnnouncesNothing(t *testing.T) {
	w, j := newAnnouncing()
	w.Flush()
	decideRange(w, 1, 1, 1)
	w.Flush()
	w.Flush()
	w.Submit(testHash('t', 99))
	w.Stored(testVertex(0, 1))
	w.Flush()

	equal(t, "announcements", len(j.said), 1)
	equal(t, "number", j.said[0].Number, 1)
	equal(t, "snapshot", w.Snapshot().Number, 1)
}

// TestAnnounce_DescribesTwentyTransactionsAndCountsTheRest checks the bound on descriptions.
func TestAnnounce_DescribesTwentyTransactionsAndCountsTheRest(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 5, 7)
	w.Flush()

	a := j.latest(t)
	equal(t, "described", len(a.Txs), maxDescribed)
	equal(t, "left out", a.TxsLeftOut, 15)
	equal(t, "rounds", len(a.Rounds), 5)
	for i, round := range a.Rounds {
		equal(t, "round", round.Number, uint64(i+1))
		equal(t, "executed", round.Executed, 7)
	}
}

// TestAnnounce_AnOutcomeLearnedLaterIsAnnounced checks an outcome learned before and after
// its transaction is announced.
func TestAnnounce_AnOutcomeLearnedLaterIsAnnounced(t *testing.T) {
	w, j := newAnnouncing()
	first, second := entrusted(1, 1), entrusted(2, 1)
	w.Decide(committed(1, first, second))

	w.Learn(first.Hash, consensus.OutcomeSucceeded, DoubtNone, nil)
	w.Flush()
	equal(t, "outcomes in the first", len(j.latest(t).Outcomes), 0)
	equal(t, "outcome as it is described", j.latest(t).Txs[0].Outcome, consensus.OutcomeSucceeded)

	w.Asking(second.Hash)
	w.Flush()
	equal(t, "announcements after a question", len(j.said), 1)

	w.Learn(second.Hash, consensus.OutcomeUnknown, DoubtTooFew, nil)
	w.Learn(second.Hash, consensus.OutcomeFailed, DoubtNone, nil)
	w.Flush()
	equal(t, "outcomes in the second", len(j.latest(t).Outcomes), 1)
	equal(t, "outcome", j.latest(t).Outcomes[0].Outcome, consensus.OutcomeFailed)
	equal(t, "described again", len(j.latest(t).Txs), 0)
}

// TestAnnounce_FieldsAreInTheOrderAReaderAppliesThem checks that a vertex comes after the
// number of its producer, and what a round is after what its vertices say of it.
func TestAnnounce_FieldsAreInTheOrderAReaderAppliesThem(t *testing.T) {
	var fields []string
	for _, field := range reflect.VisibleFields(reflect.TypeFor[Announcement]()) {
		fields = append(fields, field.Name)
	}

	want := []string{"Number", "Producers", "Vertices", "Rounds", "Txs", "TxsLeftOut", "Outcomes"}
	if !slices.Equal(fields, want) {
		t.Fatalf("fields: got %v, want %v", fields, want)
	}
}

// TestAnnounce_AProducerIsNamedOnce checks the numbers that stand for keys.
func TestAnnounce_AProducerIsNamedOnce(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 1, 0)
	w.Stored(testVertex(2, 1))
	w.Stored(testVertex(2, 2))
	w.Flush()
	equal(t, "named first", len(j.latest(t).Producers), 2)

	w.Stored(testVertex(3, 2))
	w.Stored(testVertex(3, 3))
	w.Flush()

	a := j.latest(t)
	equal(t, "named next", len(a.Producers), 1)
	equal(t, "number", a.Producers[0], NumberedKey{Number: 3, Key: testHash('p', 3)})
	equal(t, "producer already named", a.Vertices[0].Entries[0].Producer, 2)
	equal(t, "signed", a.Vertices[0].Signed, 20)
	equal(t, "numbers of a snapshot", len(w.Snapshot().Producers), 3)
}

// TestAnnounce_AFinalRoundWhoseCountGrowsIsAnnouncedAgain checks what a late vertex changes.
func TestAnnounce_AFinalRoundWhoseCountGrowsIsAnnouncedAgain(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 3, 1)
	w.Flush()

	w.Stored(testVertex(1, 2))
	w.Decide(committed(4, testTx(1, 1)))
	w.Flush()

	a := j.latest(t)
	equal(t, "late vertices", a.Vertices[0].Round, 1)
	equal(t, "rounds", len(a.Rounds), 3)
	equal(t, "round", a.Rounds[0].Number, 1)
	equal(t, "executed", a.Rounds[0].Executed, 2)
	equal(t, "signed", a.Rounds[0].Signed, 10)
	equal(t, "final with", a.Rounds[0].FinalWith, 2)
}

// TestAnnounce_AFinalRoundCarriesItsTimeToFinal checks what a reader learns without the
// vertices, which left with an earlier announcement.
func TestAnnounce_AFinalRoundCarriesItsTimeToFinal(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 1, 0)
	w.Stored(testVertex(2, 1))
	w.Flush()
	decideRange(w, 2, 3, 0)
	w.Flush()

	a := j.latest(t)
	equal(t, "vertices", len(a.Vertices), 0)
	equal(t, "round", a.Rounds[1].Number, 2)
	equal(t, "time to final", a.Rounds[1].FinalAfter, committed(3).At-testVertex(2, 1).At)
}

// TestAnnounce_AWeightLearnedLateIsAnnounced checks a round whose weights come with the decision.
func TestAnnounce_AWeightLearnedLateIsAnnounced(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 2, 0)
	light := testVertex(1, 1)
	light.Weight, light.Total = 0, 0
	w.Stored(light)
	w.Flush()
	equal(t, "signed at first", j.latest(t).Vertices[0].Signed, 0)

	w.Stored(testVertex(1, 1))
	w.Flush()
	equal(t, "vertices", len(j.latest(t).Vertices), 0)
	equal(t, "signed", j.latest(t).Rounds[0].Signed, 10)
}

// TestAnnounce_TooMuchAtOnceSendsEveryoneToASnapshot checks each bound, closed both ways.
func TestAnnounce_TooMuchAtOnceSendsEveryoneToASnapshot(t *testing.T) {
	tooMuch := map[string]func(w *Window){
		"rounds": func(w *Window) { decideRange(w, 2, 2+maxRounds, 0) },
		"vertices": func(w *Window) {
			for n := range uint64(maxVertices + 1) {
				w.Stored(testVertex(1+n/100, n%100))
			}
		},
		"outcomes": func(w *Window) {
			for n := range uint64(maxOutcomes + 1) {
				w.Learn(testHash('t', n), consensus.OutcomeSucceeded, DoubtNone, nil)
			}
		},
	}
	closing := map[string]func(w *Window){
		"flush":    (*Window).Flush,
		"snapshot": func(w *Window) { w.Snapshot() },
	}

	for what, happen := range tooMuch {
		for how, end := range closing {
			t.Run(what+" closed by "+how, func(t *testing.T) {
				w, j := newAnnouncing()
				txs := make([]consensus.DecidedTx, maxOutcomes+1)
				for n := range txs {
					txs[n] = entrusted(uint64(n), 1)
				}
				w.Decide(committed(1, txs...))
				w.Flush()

				happen(w)
				equal(t, "given up", w.draft.overflow, true)
				equal(t, "vertices kept", len(w.draft.vertices), 0)
				changed := w.Changed()
				end(w)
				<-changed

				_, last, ok := w.After(1)
				equal(t, "reader accepted", ok, false)
				equal(t, "last", last, 2)
				equal(t, "announcements", len(j.said), 1)
				equal(t, "snapshot", w.Snapshot().Number, 2)

				w.Stored(testVertex(2, 200))
				w.Flush()
				messages, _, ok := w.After(2)
				equal(t, "reader accepted after its snapshot", ok, true)
				equal(t, "messages", len(messages), 1)
			})
		}
	}
}

// TestAnnounce_ASnapshotOfAnEmptyWindowIsFollowed checks a reader that arrives first.
func TestAnnounce_ASnapshotOfAnEmptyWindowIsFollowed(t *testing.T) {
	w, j := newAnnouncing()
	s := w.Snapshot()
	equal(t, "number", s.Number, 0)
	equal(t, "rounds", len(s.Rounds), 0)
	equal(t, "series", s.Series, w.Series())
	if s.Series == 0 {
		t.Fatal("the series is 0")
	}

	messages, last, ok := w.After(0)
	equal(t, "accepted", ok, true)
	equal(t, "messages", len(messages), 0)
	equal(t, "last", last, 0)

	decideRange(w, 1, 1, 1)
	w.Flush()
	messages, last, ok = w.After(0)
	equal(t, "accepted then", ok, true)
	equal(t, "messages then", len(messages), 1)
	equal(t, "last then", last, 1)

	reader := newReplica(t, s)
	reader.apply(t, j.latest(t))
	reader.matches(t, w)
}

// TestAnnounce_ANewSeriesWhenNumbersRunOut checks that no reader mixes the two series.
func TestAnnounce_ANewSeriesWhenNumbersRunOut(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 1, 0)
	old := w.Series()

	const perRound = 100
	for n := range uint64(maxProducers) {
		w.Stored(testVertex(1+n/perRound, n))
		if n%1_000 == 0 {
			w.Flush()
		}
	}
	w.Flush()
	before := j.latest(t).Number
	equal(t, "series", w.Series(), old)
	held := w.Snapshot().Producers

	last := uint64(maxProducers)
	w.Stored(testVertex(1+last/perRound, last))
	if w.Series() == old || w.Series() == 0 {
		t.Fatal("the series is the same, or 0")
	}
	equal(t, "numbers read before", held[len(held)-1].Number, maxProducers)

	s := w.Snapshot()
	equal(t, "series of the snapshot", s.Series, w.Series())
	if _, _, ok := w.After(before); ok {
		t.Fatal("a reader of the old series is accepted")
	}

	reader := newReplica(t, s)
	w.Stored(testVertex(1+last/perRound, last+1))
	w.Flush()
	reader.apply(t, j.latest(t))
	reader.matches(t, w)
}
