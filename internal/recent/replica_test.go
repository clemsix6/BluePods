package recent

import (
	"math"
	"slices"
	"sync"
	"testing"

	"BluePods/internal/consensus"
)

// journal stands for the encoder: it keeps every announcement the window closes.
type journal struct {
	mu    sync.Mutex      // mu guards said
	said  []*Announcement // said holds the announcements in order
	bytes int             // bytes is the size of the message given for each
}

// encode records an announcement and returns a message of the size wanted.
func (j *journal) encode(a *Announcement) []byte {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.said = append(j.said, a)

	return make([]byte, j.bytes)
}

// latest returns the last announcement closed.
func (j *journal) latest(t *testing.T) *Announcement {
	t.Helper()
	j.mu.Lock()
	defer j.mu.Unlock()

	if len(j.said) == 0 {
		t.Fatal("nothing was announced")
	}

	return j.said[len(j.said)-1]
}

// newAnnouncing returns a window with what it announces.
func newAnnouncing() (*Window, *journal) {
	j := &journal{bytes: 100}

	return newTestWindow(func(c *Config) { c.Encode = j.encode }), j
}

// replica is what a reader knows from a snapshot and the announcements it followed.
type replica struct {
	number    uint64                    // number is the last announcement applied
	lowest    uint64                    // lowest is the oldest round of the snapshot
	newest    Position                  // newest is the latest transaction told
	start     Position                  // start is the latest transaction of the snapshot, below every other when it has none
	any       bool                      // any is true once a transaction was told
	told      int                       // told counts the transactions the announcements told or left out
	rounds    map[uint64]Round          // rounds holds the rounds as told, without vertices
	vertices  map[uint64][]VertexEntry  // vertices holds the vertices told, by round
	txs       map[consensus.Hash]*Tx    // txs holds the transactions told
	producers map[uint16]consensus.Hash // producers holds the numbers told
	numbers   map[consensus.Hash]uint16 // numbers is the reverse of producers
}

// newReplica starts a reader from a snapshot.
func newReplica(t *testing.T, s Snapshot) *replica {
	t.Helper()

	r := &replica{
		number: s.Number, lowest: math.MaxUint64,
		rounds: map[uint64]Round{}, vertices: map[uint64][]VertexEntry{}, txs: map[consensus.Hash]*Tx{},
		producers: map[uint16]consensus.Hash{}, numbers: map[consensus.Hash]uint16{},
	}
	r.name(t, s.Producers)

	for _, round := range s.Rounds {
		r.lowest = min(r.lowest, round.Number)
		for _, v := range round.Vertices {
			if r.numbers[*v.Producer] == 0 {
				t.Fatalf("round %d: a producer of the snapshot has no number", round.Number)
			}
			r.vertices[round.Number] = append(r.vertices[round.Number], VertexEntry{r.numbers[*v.Producer], v.Txs, v.At})
		}
		round.Vertices = nil
		r.rounds[round.Number] = round
	}

	for i, tx := range s.Txs {
		r.txs[tx.Hash] = tx
		if i == 0 {
			r.start, r.newest, r.any = tx.Position, tx.Position, true
		}
	}

	return r
}

// name records numbers, each given once.
func (r *replica) name(t *testing.T, producers []NumberedKey) {
	t.Helper()

	for _, p := range producers {
		if p.Number == 0 || r.numbers[p.Key] != 0 || r.producers[p.Number] != (consensus.Hash{}) {
			t.Fatalf("announcement after %d: number %d given twice", r.number, p.Number)
		}
		r.producers[p.Number], r.numbers[p.Key] = p.Key, p.Number
	}
}

// apply follows one announcement, and fails on a gap or a transaction told twice.
func (r *replica) apply(t *testing.T, a *Announcement) {
	t.Helper()
	equal(t, "number", a.Number, r.number+1)
	r.name(t, a.Producers)
	r.number = a.Number

	for _, group := range a.Vertices {
		round := r.rounds[group.Round]
		round.Number, round.Signed, round.Total = group.Round, group.Signed, group.Total
		r.rounds[group.Round] = round
		for _, entry := range group.Entries {
			if r.producers[entry.Producer] == (consensus.Hash{}) {
				t.Fatalf("announcement %d: producer %d was never named", a.Number, entry.Producer)
			}
		}
		r.vertices[group.Round] = append(r.vertices[group.Round], group.Entries...)
	}

	for _, round := range a.Rounds {
		r.rounds[round.Number] = round
	}

	for _, tx := range a.Txs {
		if r.any && tx.Position.compare(r.newest) <= 0 {
			t.Fatalf("announcement %d: transaction %v told after %v", a.Number, tx.Position, r.newest)
		}
		r.newest, r.any, r.txs[tx.Hash] = tx.Position, true, tx
	}

	r.told += len(a.Txs) + int(a.TxsLeftOut)

	for _, tx := range a.Outcomes {
		r.txs[tx.Hash] = tx
	}
}

// matches compares what the reader knows with the window it followed, from the oldest round
// and transaction of its snapshot.
func (r *replica) matches(t *testing.T, w *Window) {
	t.Helper()

	for _, want := range w.Rounds(math.MaxUint64, math.MaxInt) {
		if want.Number < r.lowest {
			break
		}

		var entries []VertexEntry
		for _, v := range want.Vertices {
			entries = append(entries, VertexEntry{r.numbers[*v.Producer], v.Txs, v.At})
		}
		want.Vertices = nil

		if got := r.rounds[want.Number]; !sameRound(got, want) {
			t.Fatalf("round %d:\ngot  %+v\nwant %+v", want.Number, got, want)
		}
		if got := r.vertices[want.Number]; !slices.Equal(got, entries) {
			t.Fatalf("round %d: got %d vertices, want %d:\n%v\n%v", want.Number, len(got), len(entries), got, entries)
		}
	}

	r.matchesTxs(t, w)
}

// sameRound compares two rounds without their vertices.
func sameRound(a, b Round) bool {
	return a.Number == b.Number && a.FinalWith == b.FinalWith && a.FinalAt == b.FinalAt &&
		a.FinalAfter == b.FinalAfter &&
		a.State == b.State && a.Clock == b.Clock && a.Signed == b.Signed && a.Total == b.Total &&
		a.Executed == b.Executed && a.Refused == b.Refused
}

// matchesTxs checks that every transaction decided since the snapshot was told once or
// counted as left out, and that the outcomes told are the latest.
func (r *replica) matchesTxs(t *testing.T, w *Window) {
	t.Helper()
	decided := 0

	for _, want := range w.Transactions(Latest, math.MaxInt) {
		if want.Position.compare(r.start) > 0 {
			decided++
		}
		if got := r.txs[want.Hash]; got != nil && (got.Outcome != want.Outcome || got.Position != want.Position) {
			t.Fatalf("transaction %v: got outcome %d at %v, want %d", want.Position, got.Outcome, got.Position, want.Outcome)
		}
	}

	equal(t, "transactions told or left out", r.told, decided)
}
