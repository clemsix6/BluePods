package consensus

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"math/rand"
	"slices"
	"testing"

	"BluePods/internal/state"
	"BluePods/internal/types"
)

// opKind is what one operation of a history does.
type opKind int

const (
	opBond       opKind = iota // opBond adds to a validator's own stake
	opUnbond                   // opUnbond takes from it
	opDelegate                 // opDelegate puts a delegator's tokens behind a validator
	opUndelegate               // opUndelegate withdraws a position whole
	opLeave                    // opLeave asks for a validator's departure
	opSpend                    // opSpend pays fees into the open epoch's pool
)

// historyOp is one operation of a history.
type historyOp struct {
	kind      opKind // kind is what the operation does
	validator Hash   // validator is the one the operation is about
	actor     Hash   // actor is the participant whose coin moves
	amount    uint64 // amount is the number of tokens it asks to move
}

// lateVertex is a vertex of a history, committed at its round or a little after.
type lateVertex struct {
	producer    testValidator // producer signs it
	round       uint64        // round is the round it belongs to
	copy        byte          // copy tells apart the vertices of one producer in one round
	committedAt uint64        // committedAt is the round whose commit carries it
}

// history is one random life of a network, played at once on several nodes and on the
// model.
type history struct {
	seed       int64           // seed reproduces the history
	rng        *rand.Rand      // rng draws everything that happens
	unit       uint64          // unit is the scale of the amounts
	model      *rewardModel    // model says what the whitepaper expects
	nodes      []*historyNode  // nodes are one left alone, one restarted, one resynced
	validators []testValidator // validators are the founders
	delegators []Hash          // delegators hold a purse and no validator
	late       []lateVertex    // late holds the vertices not committed yet
}

// newHistory draws a network and opens it on every node.
func newHistory(t *testing.T, seed int64) *history {
	t.Helper()

	rng := rand.New(rand.NewSource(seed))
	pick := func(values ...uint64) uint64 { return values[rng.Intn(len(values))] }

	h := &history{seed: seed, rng: rng, unit: pick(1, 1_000_000_000, 1<<55), delegators: []Hash{{0xD1}, {0xD2}, {0xD3}}}
	h.model = newRewardModel(pick(1, 2, 3, 5, 10), rng.Intn(3), pick(0, 200, 1000))

	for range 1 + rng.Intn(5) {
		var seed [ed25519.SeedSize]byte
		rng.Read(seed[:])
		key := ed25519.NewKeyFromSeed(seed[:])
		h.validators = append(h.validators, testValidator{privKey: key, pubKey: Hash(key.Public().(ed25519.PublicKey))})
	}

	h.fund()
	for range 3 {
		h.nodes = append(h.nodes, h.openNode(t))
	}

	return h
}

// fund gives every participant its tokens in the model, and seats the founders. One
// validator in six designates no reward coin.
func (h *history) fund() {
	for _, v := range h.validators {
		h.model.members[v.pubKey] = &modelStake{self: h.unit * uint64(1+h.rng.Intn(5)), positions: map[Hash]uint64{}}
		h.model.purses[v.pubKey] = h.unit * 20
		if h.rng.Intn(6) > 0 {
			h.model.rewards[v.pubKey] = 0
		}
	}
	for _, d := range h.delegators {
		h.model.purses[d] = h.unit * 20
	}

	h.model.seats[0] = map[Hash]*modelStake{}
	for _, v := range h.validators {
		h.model.freeze(v.pubKey)
	}
}

// openNode opens a node on the founding state the model holds.
func (h *history) openNode(t *testing.T) *historyNode {
	t.Helper()

	n := &historyNode{db: newTestStorage(t), key: h.validators[0], opts: []Option{
		WithListenerMode(), WithDeferredStart(), WithEpochLength(h.model.epochLength),
		WithMaxChurnPerEpoch(h.model.maxChurn), WithThermostat(thermostatParams{AutoRestakeMille: h.model.restakeMille}),
	}}

	vs := NewValidatorSet(nil)
	for _, v := range h.validators {
		vs.AddWithStake(v.pubKey, "", [48]byte{}, h.model.members[v.pubKey].self, 0, false)
	}
	n.open(vs)

	var coins uint64
	for _, owner := range ascending(h.model.purses) {
		n.state.SetObject(buildTestCoinObject(purseOf(owner), h.model.purses[owner], owner, 0))
		coins += h.model.purses[owner]
	}
	for _, v := range ascending(h.model.rewards) {
		n.state.SetObject(buildTestCoinObject(rewardCoinOf(v), 0, v, 0))
		n.dag.validators.SetRewardCoin(v, rewardCoinOf(v))
	}
	n.state.SetCoinsTotal(coins)
	n.state.SetTotalSupply(coins + n.dag.totalBonded())

	freezeGenesis(n.dag)
	n.dag.AdoptState()

	return n
}

// play runs the history and returns how many epochs were paid. A network whose last
// validator left decides nothing more, so the history ends there.
func (h *history) play(t *testing.T) int {
	t.Helper()

	for round := uint64(1); round <= max(24, 12*h.model.epochLength); round++ {
		h.disturb(t)
		h.produceVertices(round)
		vertices, ops := h.dueVertices(round), h.drawOps()

		for _, v := range vertices {
			h.model.produce(v.producer.pubKey, v.round)
		}
		var want []bool
		for _, op := range ops {
			want = append(want, h.model.apply(op, round))
		}
		for i, n := range h.nodes {
			if got := n.commit(t, round, vertices, ops); !slices.Equal(got, want) {
				t.Fatalf("seed %d, round %d, node %d: verdicts %v on %v, want %v", h.seed, round, i, got, ops, want)
			}
		}

		if round%h.model.epochLength == 0 {
			h.model.boundary()
		}
		h.check(t, round)

		if len(h.model.seats[h.model.epoch]) == 0 {
			break
		}
	}

	for _, n := range h.nodes {
		n.dag.Close()
	}

	return h.model.paid
}

// disturb restarts and resyncs the last two nodes now and then.
func (h *history) disturb(t *testing.T) {
	t.Helper()

	if h.rng.Intn(4) == 0 {
		h.nodes[1].restart()
	}
	if h.rng.Intn(8) == 0 {
		h.nodes[2].resync(t, h.nodes[0])
	}
	if h.rng.Intn(6) == 0 {
		h.nodes[2].restart()
	}
}

// produceVertices draws a round's vertices: each validator is silent for whole epochs,
// skips rounds, sometimes signs two vertices for one round, and is sometimes committed
// late, never past the epoch that follows. All are there in the first round: no real
// network reaches a boundary before its first committed vertex.
func (h *history) produceVertices(round uint64) {
	if round == 1 {
		for _, v := range h.validators {
			h.late = append(h.late, lateVertex{producer: v, round: round, committedAt: round})
		}
		return
	}

	for i, v := range h.validators {
		if silent := (uint64(i)+round/h.model.epochLength)%4 == 3; silent || h.rng.Intn(5) == 0 {
			continue
		}

		copies := 1
		if h.rng.Intn(4) == 0 {
			copies = 2
		}
		for c := range copies {
			delay := min(uint64(h.rng.Intn(3)), h.model.epochLength-1)
			h.late = append(h.late, lateVertex{producer: v, round: round, copy: byte(c + 1), committedAt: round + delay})
		}
	}
}

// dueVertices takes the vertices a round commits out of those waiting.
func (h *history) dueVertices(round uint64) []lateVertex {
	var due, waiting []lateVertex
	for _, v := range h.late {
		if v.committedAt <= round {
			due = append(due, v)
		} else {
			waiting = append(waiting, v)
		}
	}
	h.late = waiting

	return due
}

// drawOps draws the operations of a round. Many are refused, for want of tokens, of a
// position or of a validator that still takes delegations.
func (h *history) drawOps() []historyOp {
	kinds := []opKind{opBond, opUnbond, opDelegate, opDelegate, opUndelegate, opSpend, opSpend}

	var ops []historyOp
	for range h.rng.Intn(4) {
		op := historyOp{
			kind:      kinds[h.rng.Intn(len(kinds))],
			validator: h.validators[h.rng.Intn(len(h.validators))].pubKey,
			actor:     h.delegators[h.rng.Intn(len(h.delegators))],
			amount:    h.unit*uint64(h.rng.Intn(3)) + uint64(h.rng.Intn(7)) + 1,
		}
		if h.rng.Intn(20) == 0 {
			op.kind = opLeave
		}
		if op.kind == opBond || op.kind == opUnbond {
			op.actor = op.validator
		}
		ops = append(ops, op)
	}

	return ops
}

// check compares the nodes with each other, and the first one with the model.
func (h *history) check(t *testing.T, round uint64) {
	t.Helper()

	want := h.nodes[0].fingerprint()
	for i, n := range h.nodes[1:] {
		if got := n.fingerprint(); got != want {
			t.Fatalf("seed %d, round %d: node %d differs from the one left alone\n%s\n--- want\n%s", h.seed, round, i+1, got, want)
		}
	}

	if got, want := h.nodes[0].describe(t, h), h.model.describe(h); got != want {
		t.Fatalf("seed %d, round %d, epochs of %d, cap %d, restake %d: the node holds\n%s--- the whitepaper wants\n%s",
			h.seed, round, h.model.epochLength, h.model.maxChurn, h.model.restakeMille, got, want)
	}

	h.checkSupply(t, round)
}

// describe writes what the model holds for every participant.
func (m *rewardModel) describe(h *history) string {
	var b bytes.Buffer
	for _, v := range h.validators {
		member, seat := m.members[v.pubKey], m.seats[m.epoch][v.pubKey]
		fmt.Fprintf(&b, "%x: member %v, seat %v, reward coin %d\n", v.pubKey[:3], member != nil, seat != nil, m.rewards[v.pubKey])
		if member == nil {
			continue
		}
		fmt.Fprintf(&b, "  own stake %d, delegated %d\n", member.self, member.delegated())
		for _, d := range h.delegators {
			fmt.Fprintf(&b, "  position %d\n", member.positions[d])
		}
	}
	for _, owner := range ascending(m.purses) {
		fmt.Fprintf(&b, "purse of %x: %d\n", owner[:3], m.purses[owner])
	}

	return b.String()
}

// checkSupply recounts the coins of the first node, and checks that no token appeared or
// vanished and that nothing is kept of the epochs already paid.
func (h *history) checkSupply(t *testing.T, round uint64) {
	t.Helper()

	n := h.nodes[0]
	var counted uint64
	_ = state.IterateObjects(n.db, func(_ [32]byte, data []byte) error {
		if types.GetRootAsObject(data, 0).Kind() == types.ObjectKindCoin {
			balance, _ := readCoinBalance(data)
			counted += balance
		}
		return nil
	})

	total := counted + n.dag.totalBonded() + n.dag.totalEpochFees()
	if counted != n.state.CoinsTotal() || total != n.state.TotalSupply() {
		t.Fatalf("seed %d, round %d: %d in coins (counter %d), %d with the stakes and the pools, supply %d",
			h.seed, round, counted, n.state.CoinsTotal(), total, n.state.TotalSupply())
	}

	for epoch := range n.dag.epochRoundsProduced {
		if epoch+1 < n.dag.currentEpoch {
			t.Fatalf("seed %d, round %d: the rounds of epoch %d are still kept in epoch %d", h.seed, round, epoch, n.dag.currentEpoch)
		}
	}
}

// TestRewards_FollowTheWhitepaper plays random histories, with their bonds, delegations,
// departures, late and doubled vertices, on a node left alone, one that restarts and one
// that resyncs. After every round the three must be identical to the byte, and hold what
// the model written from the whitepaper holds.
func TestRewards_FollowTheWhitepaper(t *testing.T) {
	const histories = 60

	paid := 0
	for seed := range int64(histories) {
		paid += newHistory(t, seed).play(t)
	}

	if paid < histories {
		t.Fatalf("%d epochs paid over %d histories: the test proves too little", paid, histories)
	}
	t.Logf("%d histories, %d epochs paid", histories, paid)
}
