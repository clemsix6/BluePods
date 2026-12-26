package recent

import (
	"math"
	"math/rand/v2"

	"BluePods/internal/consensus"
)

// maxProducers is the number of producers one series can number.
const maxProducers = math.MaxUint16

// NumberedKey gives the short number that stands for a producer in a series.
type NumberedKey struct {
	Number uint16         // Number stands for the key, from 1
	Key    consensus.Hash // Key is the producer
}

// series gives producers their numbers. It is drawn at random, so that numbers given before
// a restart are never taken for its own.
type series struct {
	id      uint64                    // id names the series, never 0
	numbers map[consensus.Hash]uint16 // numbers finds the number of a producer
	given   []NumberedKey             // given lists the numbers in order; it is only appended to, since readers may hold it
}

// newSeries draws a series other than the one before.
func newSeries(before uint64) series {
	id := rand.Uint64()
	for id == 0 || id == before {
		id = rand.Uint64()
	}

	return series{id: id, numbers: make(map[consensus.Hash]uint16)}
}

// producerNumber returns the number of a producer, and announces it the first time. When
// numbers run out, a new series starts.
func (w *Window) producerNumber(key consensus.Hash) uint16 {
	if number, known := w.series.numbers[key]; known {
		return number
	}

	if len(w.series.given) >= maxProducers {
		w.renewSeries()
	}

	return w.giveNumber(key)
}

// giveNumber returns the number of a producer in this series, which it gives if needed.
func (w *Window) giveNumber(key consensus.Hash) uint16 {
	if number, known := w.series.numbers[key]; known {
		return number
	}

	named := NumberedKey{Number: uint16(len(w.series.given) + 1), Key: key}
	w.series.numbers[key] = named.Number
	w.series.given = append(w.series.given, named)
	if !w.draft.overflow {
		w.draft.producers = append(w.draft.producers, named)
	}

	return named.Number
}

// renewSeries starts a new series. The announcement in progress speaks in the old numbers,
// so every reader needs a snapshot, whose producers all have a number again.
func (w *Window) renewSeries() {
	w.draft.spoil()
	w.series = newSeries(w.series.id)

	for _, round := range w.latestRounds(math.MaxUint64, snapshotRounds) {
		for i := range round.Vertices {
			w.giveNumber(*round.Vertices[i].Producer)
		}
	}
}
