package recent

import (
	"math"
	"math/rand/v2"
	"reflect"
	"slices"
	"testing"
	"time"

	"BluePods/internal/consensus"
)

const (
	// networks is the number of random networks compared with the model.
	networks = 200

	// networkRounds is the number of rounds each of them decides.
	networkRounds = 40

	// networkEpoch is the number of rounds of an epoch in those networks.
	networkEpoch = 15
)

// network drives a window and its model with the same random events.
type network struct {
	rng       *rand.Rand              // rng draws the events; its seed names the network
	w         *Window                 // w is the window under test
	m         *model                  // m is its plain counterpart
	producers uint64                  // producers is the number of validators
	clock     int64                   // clock is the time, for the network and for the node
	round     uint64                  // round is the last round decided
	skips     int                     // skips counts the anchors skipped in a row
	known     []consensus.DecidedTx   // known holds the transactions decided
	waiting   []consensus.Hash        // waiting holds the transactions submitted
	drawn     uint64                  // drawn numbers the transactions
	holders   *consensus.ValidatorSet // holders is the validator set, replaced as validators register
}

// newNetwork returns a random network, with bounds that some of them reach.
func newNetwork(seed uint64) *network {
	n := &network{rng: rand.New(rand.NewPCG(seed, 0)), m: &model{}, clock: testStart}
	n.producers = 3 + n.rng.Uint64N(28)
	n.round = n.rng.Uint64N(1_000)

	n.w = newTestWindow(func(c *Config) {
		c.Rounds = 12 + n.rng.IntN(50)
		c.Bytes = 150_000 + n.rng.IntN(1_000_000)
	})
	n.m.firsts = &firsts{
		size: uint64(n.w.cfg.Rounds), first: map[consensus.Hash]uint64{}, counted: map[consensus.Hash]map[uint64]bool{},
	}
	n.w.now = func() time.Time { return time.UnixMilli(n.clock) }

	return n
}

// chance is true once in count.
func (n *network) chance(count int) bool {
	return n.rng.IntN(count) == 0
}

// vertex draws a vertex of a round: sometimes a second one of its producer, sometimes with
// its weight or its arrival unknown.
func (n *network) vertex(round uint64) consensus.StoredVertex {
	producer := n.rng.Uint64N(n.producers)
	v := testVertex(round, producer)
	v.Weight, v.Total, v.At = 1+producer, n.total(), n.clock-n.rng.Int64N(500)

	if n.chance(10) {
		v.Hash = testHash('w', round<<16|producer)
	}
	if n.chance(5) {
		v.Weight, v.Total = 0, 0
	}
	if n.chance(20) {
		v.At = 0
	}

	return v
}

// total returns the weight of all holders. It grows as validators register, from less than
// what the producers of a round may weigh together.
func (n *network) total() uint64 {
	all := n.producers * (n.producers + 1) / 2

	return all/2 + all*uint64(len(n.m.decided))/networkRounds
}

// register returns the validator set of the next round, which sometimes grew.
func (n *network) register() *consensus.ValidatorSet {
	if n.holders == nil || n.chance(3) {
		keys := make([]consensus.Hash, len(n.m.decided)+1)
		for i := range keys {
			keys[i] = testHash('p', uint64(i))
		}
		n.holders = consensus.NewValidatorSet(keys)
	}

	return n.holders
}

// store stores vertices around the last decided round, late ones included.
func (n *network) store() {
	for range n.rng.Uint64N(2 * n.producers) {
		v := n.vertex(n.near(4) + n.rng.Uint64N(4))
		n.w.Stored(v)
		n.m.store(v)
		n.m.follow([]consensus.StoredVertex{v}, v.Round, n.w.Start())
	}

	if n.chance(100) {
		v := n.vertex(n.round + uint64(max(n.w.cfg.Rounds, catchUpLag)) + 1 + n.rng.Uint64N(10))
		n.w.Stored(v)
		n.m.glimpse(v)
	}
}

// near draws a round at most back rounds below the next one to decide.
func (n *network) near(back uint64) uint64 {
	return n.round + 1 - min(n.rng.Uint64N(back+1), n.round+1)
}

// submit submits a transaction that will be decided, or not.
func (n *network) submit() {
	n.drawn++
	hash := testHash('t', n.drawn)
	n.w.Submit(hash)
	n.m.step++
	n.m.submitted = append(n.m.submitted, submitted{hash, n.m.step})
	n.waiting = append(n.waiting, hash)
}

// tx draws a transaction decided by the next round, submitted here or not.
func (n *network) tx() consensus.DecidedTx {
	n.drawn++
	tx := testTx(n.drawn, n.near(3))
	if len(n.waiting) > 0 && n.chance(2) {
		tx.Hash, n.waiting = n.waiting[0], n.waiting[1:]
	}

	switch n.rng.IntN(4) {
	case 0:
		tx.Outcome, tx.Reason = consensus.OutcomeRefused, consensus.FailVersion
	case 1:
		tx.Outcome, tx.Scope = consensus.OutcomeUnknown, consensus.ScopeHolders
		tx.AskReplication = uint16(n.rng.IntN(3))
	}

	return tx
}

// decide decides the next round, with copies that prove nothing about genuine transactions.
func (n *network) decide() {
	r := committed(n.round + 1)
	r.Clock, r.At = n.clock-n.rng.Int64N(300), n.clock
	r.Epoch, r.Holders = r.Round/networkEpoch, n.register()
	if n.skips < 3 && n.chance(4) {
		r.Committed, r.Clock = false, 0
		n.skips++
	} else {
		n.skips = 0
	}

	for range n.rng.IntN(6) {
		r.Txs = append(r.Txs, n.tx())
		r.Vertices = append(r.Vertices, n.vertex(n.near(3)))
	}
	if len(n.waiting) > 0 && n.chance(2) {
		r.Refused = append(r.Refused, consensus.RefusedCopy{Hash: n.waiting[0], Reason: consensus.FailAuth})
	}
	if len(n.known) > 0 {
		copied := n.known[n.rng.IntN(len(n.known))].Hash
		r.Refused = append(r.Refused, consensus.RefusedCopy{Hash: copied, Reason: consensus.FailExpired})
		r.Repeated = append(r.Repeated, copied)
	}
	if len(n.waiting) > 0 && n.chance(10) {
		r.Repeated = append(r.Repeated, n.waiting[0])
		n.waiting = n.waiting[1:]
	}

	n.w.Decide(r)
	n.m.decide(r)
	n.m.follow(append(n.m.verticesOf(r.Round, n.m.step), r.Vertices...), r.Round, n.w.Start())
	n.round, n.known = r.Round, append(n.known, r.Txs...)
}

// learn tells what holders said of a transaction, whether or not it is for them to say.
func (n *network) learn() {
	if len(n.known) == 0 {
		return
	}

	l := learned{hash: n.known[n.rng.IntN(len(n.known))].Hash}
	switch n.rng.IntN(3) {
	case 0:
		l.outcome = consensus.OutcomeSucceeded
	case 1:
		l.outcome = consensus.OutcomeFailed
	default:
		l.doubt = DoubtDisagree
	}

	n.w.Learn(l.hash, l.outcome, l.doubt, nil)
	if _, held := n.w.Transaction(l.hash); held {
		n.m.learned = append(n.m.learned, l)
	}
	n.m.follow(nil, 0, n.w.Start())
}

// TestWindow_MatchesAPlainModel compares every answer after every round, on random networks.
func TestWindow_MatchesAPlainModel(t *testing.T) {
	dropped, measured, unmeasured, late := 0, 0, 0, 0

	for seed := range uint64(networks) {
		n := newNetwork(seed)
		first := n.round + 1
		for range networkRounds {
			n.clock += 50 + n.rng.Int64N(1_000)
			if n.chance(30) {
				n.clock += n.rng.Int64N(2 * curvePoints * curveStep)
			}

			n.store()
			n.submit()
			n.decide()
			n.learn()
			n.compare(t, seed)

			if n.w.Status().CatchingUp {
				late++
			}
		}
		for _, round := range n.w.Rounds(math.MaxUint64, math.MaxInt) {
			if round.FinalAfter != 0 {
				measured++
			} else if round.FinalWith != 0 && len(round.Vertices) > 0 {
				unmeasured++
			}
		}
		if n.w.Start() > first {
			dropped++
		}
	}

	if dropped < networks/10 || dropped == networks {
		t.Fatalf("%d networks out of %d dropped rounds: the bounds are not tried", dropped, networks)
	}
	if min(measured, unmeasured, late) < networks {
		t.Fatalf("%d rounds measured, %d not, %d decided late: one of them is not tried", measured, unmeasured, late)
	}
}

// compare checks every answer of the window against the model, cut to the window's start.
func (n *network) compare(t *testing.T, seed uint64) {
	t.Helper()

	start := n.w.Start()
	if n.w.bytes > n.w.cfg.Bytes || start < n.m.start || start+5 > n.round && start > n.m.start {
		t.Fatalf("network %d, round %d: starts at %d with %d bytes", seed, n.round, start, n.w.bytes)
	}

	n.compareRounds(t, seed, start)
	n.compareTxs(t, seed, start)
	n.compareHolders(t, seed, start)

	for producer := range n.producers {
		got, want := n.w.Presence(testHash('p', producer)), n.m.presence(testHash('p', producer), start)
		if got != want {
			t.Fatalf("network %d, round %d, producer %d: got %+v, want %+v", seed, n.round, producer, got, want)
		}
	}

	for number := range n.drawn {
		hash := testHash('t', number+1)
		reason, ok := n.w.Pending(hash)
		if wantReason, want := n.m.pending(hash); ok != want || reason != wantReason {
			t.Fatalf("network %d, round %d, transaction %d: pending %v %v, want %v %v",
				seed, n.round, number+1, ok, reason, want, wantReason)
		}
	}

	want := n.m.status()
	want.Start = start
	if got := n.w.Status(); !reflect.DeepEqual(got, want) {
		t.Fatalf("network %d, round %d:\ngot  %+v\nwant %+v", seed, n.round, got, want)
	}
}

// compareRounds checks every round held, listed and alone.
func (n *network) compareRounds(t *testing.T, seed, start uint64) {
	t.Helper()

	listed := n.w.Rounds(math.MaxUint64, math.MaxInt)
	slices.Reverse(listed)

	for number := start; number <= n.round+4; number++ {
		want := n.m.round(number)
		got, held := n.w.Round(number)
		if number > n.round && len(want.Vertices) == 0 {
			equal(t, "round nothing is known of", held, false)
			continue
		}

		if !sameRound(got, want) || !slices.EqualFunc(got.Vertices, want.Vertices, sameVertex) {
			t.Fatalf("network %d, round %d:\ngot  %+v\nwant %+v", seed, n.round, got, want)
		}
		if len(listed) == 0 || !reflect.DeepEqual(listed[0], got) {
			t.Fatalf("network %d, round %d: round %d is not listed as it is", seed, n.round, number)
		}
		listed = listed[1:]
	}

	equal(t, "rounds listed and not expected", len(listed), 0)
}

// sameVertex compares what readers see of two vertices.
func sameVertex(a, b Vertex) bool {
	return a.Hash == b.Hash && *a.Producer == *b.Producer && a.At == b.At && a.Txs == b.Txs
}

// compareHolders checks the set of every epoch, and that the memory counted is that of the
// rounds and sets held.
func (n *network) compareHolders(t *testing.T, seed, start uint64) {
	t.Helper()

	bytes := 0
	for epoch := n.m.start / networkEpoch; epoch <= n.round/networkEpoch; epoch++ {
		got, want := n.w.HoldersAt(epoch), n.m.holders(epoch, start)
		if got != want {
			t.Fatalf("network %d, round %d: the holders of epoch %d are not the last told", seed, n.round, epoch)
		}
		if want != nil {
			bytes += want.Len() * holderSize
		}
	}

	for _, entry := range n.w.ring {
		if entry != nil {
			bytes += entry.bytes
		}
	}
	equal(t, "bytes counted", n.w.bytes, bytes)
}

// compareTxs checks every transaction held: listed, by round, and alone.
func (n *network) compareTxs(t *testing.T, seed, start uint64) {
	t.Helper()

	want := n.m.txs(start)
	byRound := map[uint64][]*Tx{}
	listed := n.w.Transactions(Latest, math.MaxInt)
	equal(t, "transactions", len(listed), len(want))

	for i, tx := range listed {
		if !reflect.DeepEqual(*tx, want[i]) {
			t.Fatalf("network %d, round %d:\ngot  %+v\nwant %+v", seed, n.round, *tx, want[i])
		}
		if alone, _ := n.w.Transaction(tx.Hash); alone != tx {
			t.Fatalf("network %d, round %d: transaction %v is not found", seed, n.round, tx.Position)
		}
		byRound[tx.VertexRound] = append(byRound[tx.VertexRound], tx)
	}
	equal(t, "transactions indexed", len(n.w.index), len(want))

	for number := start; number <= n.round; number++ {
		if got := n.w.RoundTransactions(number, Latest, math.MaxInt); !slices.Equal(got, byRound[number]) {
			t.Fatalf("network %d, round %d: transactions of round %d differ", seed, n.round, number)
		}
	}
}
