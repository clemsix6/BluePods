package consensus

import (
	"bytes"
	"encoding/binary"
	"math"
	"runtime"
	"slices"
	"testing"
	"time"
)

// rangeTestTimeout is far above what reading a handful of vertices takes.
const rangeTestTimeout = 5 * time.Second

// rangeWithin reads a round span and fails the test when it does not return.
func rangeWithin(t *testing.T, s *store, from, to uint64, limit int) [][]byte {
	t.Helper()

	result := make(chan [][]byte, 1)
	go func() { result <- s.rawRange(from, to, limit) }()

	select {
	case out := <-result:
		return out
	case <-time.After(rangeTestTimeout):
		t.Fatalf("reading rounds %d to %d never returned", from, to)
		return nil
	}
}

// TestRawRange_AnySpan checks a round span asked from outside costs what the store
// holds, not what the span covers, and still returns the vertices in round order.
func TestRawRange_AnySpan(t *testing.T) {
	v := newTestValidator()
	s := newStore(newTestStorage(t))

	// Rounds are stored out of order and with holes, as a node that joined late or
	// is catching up holds them. The last one is the largest a producer can sign.
	held := []uint64{900, 3, 40, 7, math.MaxUint64}
	byRound := make(map[uint64][]byte)
	for _, round := range held {
		data, hash := buildRoundVertex(t, v, round, []Hash{{byte(round)}})
		s.add(data, hash, round, v.pubKey)
		byRound[round] = data
	}
	slices.Sort(held)

	cases := []struct {
		name     string
		from, to uint64
		limit    int
		want     []uint64
	}{
		{"every round", 0, math.MaxUint64, 256, held},
		{"above every ordinary round", 1 << 63, math.MaxUint64 - 1, 256, nil},
		{"last round alone", math.MaxUint64, math.MaxUint64, 256, held[4:]},
		{"bounds are inclusive", 7, 40, 256, []uint64{7, 40}},
		{"lowest rounds first when capped", 0, math.MaxUint64, 2, held[:2]},
		{"a hole", 8, 39, 256, nil},
		{"inverted span", 40, 7, 256, nil},
		{"no room", 0, math.MaxUint64, 0, nil},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := rangeWithin(t, s, tc.from, tc.to, tc.limit)
			if len(got) != len(tc.want) {
				t.Fatalf("got %d vertices, want %d", len(got), len(tc.want))
			}

			for i, round := range tc.want {
				if !bytes.Equal(got[i], byRound[round]) {
					t.Fatalf("vertex %d is not the one of round %d", i, round)
				}
			}
		})
	}
}

// TestRawRange_CostIgnoresTheHistory checks a request for every round costs what it
// returns, however many rounds the store holds beyond it.
func TestRawRange_CostIgnoresTheHistory(t *testing.T) {
	const (
		rounds = 200_000
		budget = 256 << 10
	)

	v := newTestValidator()
	s := newStore(newTestStorage(t))
	first, hash := buildRoundVertex(t, v, 0, nil)
	s.add(first, hash, 0, v.pubKey)

	for round := uint64(1); round < rounds; round++ {
		var hash Hash
		binary.BigEndian.PutUint64(hash[:], round)
		s.indexLocked(round, hash, v.pubKey)
	}

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	got := s.rawRange(0, math.MaxUint64, 1)
	runtime.ReadMemStats(&after)

	if len(got) != 1 || !bytes.Equal(got[0], first) {
		t.Fatalf("got %d vertices, want the first one", len(got))
	}

	if spent := after.TotalAlloc - before.TotalAlloc; spent > budget {
		t.Fatalf("one vertex out of %d rounds cost %d bytes", rounds, spent)
	}
}

// TestRawRange_AfterRestart checks the rounds are found again, in order, by a store
// reopened over the same data.
func TestRawRange_AfterRestart(t *testing.T) {
	v := newTestValidator()
	db := newTestStorage(t)
	s := newStore(db)

	want := make([][]byte, 0, 4)
	for _, round := range []uint64{12, 2, 900, 300} {
		data, hash := buildRoundVertex(t, v, round, nil)
		s.add(data, hash, round, v.pubKey)
		want = append(want, data)
	}

	got := newStore(db).rawRange(0, math.MaxUint64, 256)
	if len(got) != len(want) {
		t.Fatalf("got %d vertices, want %d", len(got), len(want))
	}

	for i, at := range []int{1, 0, 3, 2} {
		if !bytes.Equal(got[i], want[at]) {
			t.Fatalf("vertex %d is out of order", i)
		}
	}
}

// TestRawRange_ImportedRounds checks a node that has just joined serves every vertex
// its snapshot brought: the next node to join may ask it for them.
func TestRawRange_ImportedRounds(t *testing.T) {
	v := newTestValidator()
	source, joiner := newStore(newTestStorage(t)), newStore(newTestStorage(t))

	const rounds = 10
	for round := range uint64(rounds) {
		data, hash := buildRoundVertex(t, v, round, []Hash{{byte(round)}})
		source.add(data, hash, round, v.pubKey)
	}

	joiner.ImportVertices(source.ExportVertices(0, rounds-1))

	if served := len(joiner.rawRange(0, rounds-1, 2*rounds)); served != rounds {
		t.Errorf("the joiner serves %d of the %d vertices it imported", served, rounds)
	}
}
