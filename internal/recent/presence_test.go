package recent

import (
	"testing"

	"BluePods/internal/consensus"
)

// TestPresence_NeverMoreThanTheRoundsDecided checks a validator that signs everything, some
// rounds ahead of the last decided one.
func TestPresence_NeverMoreThanTheRoundsDecided(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 20 })
	decideRange(w, 1, 1, 0)

	for round := uint64(2); round <= 53; round++ {
		w.Stored(testVertex(round, 1))
		if round > 4 {
			w.Decide(committed(round - 3))
		}

		decided := w.Status().Round
		p := w.Presence(testHash('p', 1))
		if decided < 2 {
			equal(t, "presence before a round it signed is decided", p, Presence{})
			continue
		}

		equal(t, "presence", p, Presence{
			First: max(w.Start(), 2), Last: decided, Signed: uint32(decided - max(w.Start(), 2) + 1),
		})
	}
}

// TestPresence_StartsWithTheFirstRoundSigned checks a validator that joined late, then missed
// rounds, then was silent for longer than the window.
func TestPresence_StartsWithTheFirstRoundSigned(t *testing.T) {
	w := newTestWindow(func(c *Config) { c.Rounds = 5 })
	signed := map[uint64]bool{3: true, 7: true, 20: true}
	want := map[uint64]Presence{
		2:  {},
		3:  {First: 3, Last: 3, Signed: 1},
		6:  {First: 3, Last: 3, Signed: 1},
		7:  {First: 3, Last: 7, Signed: 2},
		8:  {First: 4, Last: 7, Signed: 1}, // present before the window: the rounds it missed there count against it
		11: {First: 7, Last: 7, Signed: 1},
		12: {},
		21: {First: 20, Last: 20, Signed: 1},
	}

	for round := uint64(1); round <= 21; round++ {
		if signed[round] {
			w.Stored(testVertex(round, 1))
		}
		decideRange(w, round, round, 0)

		if presence, checked := want[round]; checked {
			equal(t, "presence", w.Presence(testHash('p', 1)), presence)
		}
	}
	equal(t, "producers held", len(w.signers), 1)
}

// TestPresence_TwinsCountOnceInAnyOrder checks two vertices of one producer, each stored
// before the decision of their round, named by it, or stored after it.
func TestPresence_TwinsCountOnceInAnyOrder(t *testing.T) {
	first, second := testVertex(3, 1), testVertex(3, 1)
	second.Hash = testHash('w', 1)

	for when := range 9 {
		w := newTestWindow(func(c *Config) { c.Rounds = 4 })
		decideRange(w, 1, 2, 0)

		r := committed(3)
		times := map[consensus.Hash]int{first.Hash: when % 3, second.Hash: when / 3}
		for _, v := range []consensus.StoredVertex{first, second} {
			switch times[v.Hash] {
			case 0:
				w.Stored(v)
			case 1:
				r.Vertices = append(r.Vertices, v)
			}
		}
		w.Decide(r)
		for _, v := range []consensus.StoredVertex{first, second} {
			if times[v.Hash] == 2 {
				w.Stored(v)
			}
		}

		equal(t, "vertices", len(mustRound(t, w, 3).Vertices), 2)
		equal(t, "presence", w.Presence(testHash('p', 1)), Presence{First: 3, Last: 3, Signed: 1})

		decideRange(w, 4, 7, 0)
		equal(t, "presence once the round is dropped", w.Presence(testHash('p', 1)), Presence{})
		equal(t, "producers held", len(w.signers), 0)
	}
}

// TestPresence_AnOpenRoundDroppedCountsNothing checks a gap in the decided rounds, which
// drops rounds never decided.
func TestPresence_AnOpenRoundDroppedCountsNothing(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 1, 0)
	for round := uint64(1); round <= 3; round++ {
		w.Stored(testVertex(round, 1))
	}
	equal(t, "presence", w.Presence(testHash('p', 1)), Presence{First: 1, Last: 1, Signed: 1})

	w.Stored(testVertex(10, 1))
	decideRange(w, 9, 9, 0)
	equal(t, "presence after a gap", w.Presence(testHash('p', 1)), Presence{})

	decideRange(w, 10, 10, 0)
	equal(t, "presence once decided", w.Presence(testHash('p', 1)), Presence{First: 10, Last: 10, Signed: 1})
}
