package recent

import (
	"testing"

	"BluePods/internal/consensus"
)

// TestHolders_AGrowingSetReplacesTheOneBefore checks an epoch whose validators register while
// it lasts, and the memory counted for them.
func TestHolders_AGrowingSetReplacesTheOneBefore(t *testing.T) {
	w := newTestWindow(nil)
	keys := make([]consensus.Hash, 10)
	for i := range keys {
		keys[i] = testHash('p', uint64(i))
	}

	var held *consensus.ValidatorSet
	for round := uint64(1); round <= 20; round++ {
		r := committed(round)
		held = consensus.NewValidatorSet(keys[:min(round, 10)])
		r.Holders = held
		w.Decide(r)
	}

	equal(t, "holders", w.HoldersAt(0).Len(), 10)
	equal(t, "set", w.HoldersAt(0), held)
	equal(t, "bytes", w.bytes, 20*roundSize+10*holderSize)

	w.dropBefore(21)
	equal(t, "bytes of nothing", w.bytes, 0)
}

// TestHolders_TheLastTotalToldWins checks the weight of a round while validators register.
func TestHolders_TheLastTotalToldWins(t *testing.T) {
	w := newTestWindow(nil)
	decideRange(w, 1, 1, 0)

	for _, step := range []struct {
		producer      uint64 // producer signs a vertex of weight 10, told again when it did already
		told          uint64 // told is the total told with it
		signed, total uint64 // signed and total are what the round says then
	}{
		{1, 10, 10, 10},
		{2, 15, 15, 15}, // the first weight was measured among fewer holders
		{3, 40, 30, 40},
		{3, 50, 30, 50},
		{3, 0, 30, 50}, // an unknown total teaches nothing
	} {
		v := testVertex(2, step.producer)
		v.Total = step.told
		w.Stored(v)

		round := mustRound(t, w, 2)
		equal(t, "signed", round.Signed, step.signed)
		equal(t, "total", round.Total, step.total)
	}
}

// TestHolders_ATotalToldAgainIsAnnounced checks a total that changes without a vertex.
func TestHolders_ATotalToldAgainIsAnnounced(t *testing.T) {
	w, j := newAnnouncing()
	decideRange(w, 1, 1, 0)
	v := testVertex(2, 1)
	w.Stored(v)
	w.Flush()

	v.Total = 50
	w.Stored(v)
	w.Flush()
	equal(t, "vertices", len(j.latest(t).Vertices), 0)
	equal(t, "total", j.latest(t).Rounds[0].Total, 50)
}
