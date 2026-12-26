package scenarios

import (
	"math/big"
	"slices"
	"testing"

	"BluePods/test/harness"
)

const (
	// ledgerCommissionPercent is the validator's cut of what its delegated stake
	// earns (whitepaper, section 10).
	ledgerCommissionPercent = 10

	// ledgerFounderShare is the part of the initial supply genesis locks as the
	// founder's stake: one part in this many.
	ledgerFounderShare = 10

	// ledgerRecentRounds is how far back from the end of an epoch a validator must have
	// had a vertex committed to be seen as still counted.
	ledgerRecentRounds = 10
)

// rewardLedger recomputes what every validator and delegator must be paid, from the
// events of one node and the rules of the whitepaper. It shares no code with the node:
// a scenario reads the balances the node holds and compares.
type rewardLedger struct {
	t           *testing.T // t receives every disagreement with what the node announced
	epochLength uint64     // epochLength is the number of rounds per epoch
	founding    int        // founding is how many staked validators end the genesis committee's formation

	epoch     uint64                                // epoch is the open epoch
	formed    bool                                  // formed is set once the genesis committee stops changing
	live      map[string]*ledgerStake               // live holds each member's stake as it stands
	committee map[uint64]map[string]*ledgerStake    // committee holds the stakes each epoch opened with
	leaving   map[string]bool                       // leaving holds the members that asked to leave
	rounds    map[uint64]map[string]map[uint64]bool // rounds holds the distinct rounds each producer had committed, per epoch
	pools     map[uint64]uint64                     // pools holds the fees collected per epoch
	announced map[uint64]uint64                     // announced holds the pool the node says it distributed, per epoch
	paying    uint64                                // paying is the epoch of the vertex whose transactions are being read

	paid    map[string]uint64  // paid is what each validator's reward coin received, a returned stake included
	settled []ledgerSettlement // settled lists the epochs that paid something, in order
}

// ledgerStake is one validator's stake.
type ledgerStake struct {
	self      uint64            // self is the validator's own stake
	positions map[string]uint64 // positions holds the delegated amounts by position
}

// ledgerSettlement is one epoch whose pool was shared out.
type ledgerSettlement struct {
	epoch      uint64            // epoch is the rewarded epoch
	stakeMoved bool              // stakeMoved reports whether a stake differed between the epoch and its settlement
	earned     map[string]uint64 // earned is each validator's own part
}

// replayRewards reads node's journal up to the moment it entered epoch, and returns the
// ledger at that point.
func replayRewards(t *testing.T, node *harness.Node, founder string, supply, epochLength uint64, founding int, epoch uint64) *rewardLedger {
	t.Helper()

	l := &rewardLedger{
		t:           t,
		epochLength: epochLength,
		founding:    founding,
		live:        map[string]*ledgerStake{founder: {self: supply / ledgerFounderShare}},
		committee:   make(map[uint64]map[string]*ledgerStake),
		leaving:     make(map[string]bool),
		rounds:      make(map[uint64]map[string]map[uint64]bool),
		pools:       make(map[uint64]uint64),
		announced:   make(map[uint64]uint64),
		paid:        make(map[string]uint64),
	}
	l.committee[0] = copyStakes(l.live)

	for ev := range node.Journal().Replay() {
		l.read(ev)

		if ev.Name == "epoch.transitioned" && l.epoch == epoch {
			return l
		}
	}

	t.Fatalf("the journal never reaches epoch %d", epoch)
	return nil
}

// read applies one event.
func (l *rewardLedger) read(ev harness.Event) {
	validator := attrString(ev, "validator")
	amount := attrAmount(ev, "amount")

	switch ev.Name {
	case "consensus.vertex.committed":
		l.creditRound(attrString(ev, "producer"), attrAmount(ev, "round"))
	case "fees.deducted":
		l.pools[l.paying] += amount
	case "fees.deposit.locked":
		l.pools[l.paying] -= amount // part of the fee just read stays locked in the object
	case "epoch.validator.registered":
		l.stakeOf(validator)
		l.formGenesisCommittee()
	case "epoch.validator.deregistered":
		l.leaving[validator] = true
	case "stake.bonded":
		l.stakeOf(validator).self += amount
		l.formGenesisCommittee()
	case "stake.unbonded":
		l.stakeOf(validator).self -= amount
	case "stake.delegated":
		l.stakeOf(validator).positions[attrString(ev, "position")] += amount
	case "stake.undelegated":
		delete(l.stakeOf(validator).positions, attrString(ev, "position"))
	case "epoch.rewards.distributed":
		l.announced[attrAmount(ev, "epoch")] = attrAmount(ev, "pool")
	case "epoch.transitioned":
		l.enterEpoch(attrAmount(ev, "epoch"))
	}
}

// creditRound records a committed vertex. A boundary round closes its epoch, and a
// second vertex of the same producer and round adds nothing.
func (l *rewardLedger) creditRound(producer string, round uint64) {
	epoch := uint64(0)
	if round > 0 {
		epoch = (round - 1) / l.epochLength
	}

	if l.rounds[epoch] == nil {
		l.rounds[epoch] = make(map[string]map[uint64]bool)
	}
	if l.rounds[epoch][producer] == nil {
		l.rounds[epoch][producer] = make(map[uint64]bool)
	}

	l.rounds[epoch][producer][round] = true
	l.paying = epoch
}

// formGenesisCommittee follows the committee of epoch 0, which grows with every
// registration and bond until all founding validators are staked.
func (l *rewardLedger) formGenesisCommittee() {
	if l.formed {
		return
	}
	if l.epoch == 0 {
		l.committee[0] = copyStakes(l.live)
	}

	staked := 0
	for _, stake := range l.live {
		if stake.self > 0 {
			staked++
		}
	}
	l.formed = staked >= l.founding
}

// enterEpoch applies a boundary: the epoch before the one closing is paid, the members
// that already lost their seat get their stake back, and the next committee is the
// members that did not ask to leave.
func (l *rewardLedger) enterEpoch(opening uint64) {
	closing := opening - 1
	if closing > 0 {
		l.settle(closing-1, closing)
	}

	for validator := range l.leaving {
		stake := l.stakeOf(validator)
		if l.committee[closing][validator] == nil && len(stake.positions) == 0 {
			l.paid[validator] += stake.self
			delete(l.live, validator)
			delete(l.leaving, validator)
		}
	}

	l.committee[opening] = copyStakes(l.live)
	for validator := range l.leaving {
		delete(l.committee[opening], validator)
	}
	l.epoch = opening
}

// settle shares an epoch's pool by the stake each validator opened it with times the
// rounds it produced. A pool nobody earned joins the epoch still open.
func (l *rewardLedger) settle(epoch, open uint64) {
	pool, committee := l.pools[epoch], l.committee[epoch]
	weights, total := make(map[string]*big.Int), new(big.Int)

	for validator, stake := range committee {
		weight := new(big.Int).SetUint64(uint64(len(l.rounds[epoch][validator])))
		weights[validator] = weight.Mul(weight, new(big.Int).SetUint64(stake.total()))
		total.Add(total, weight)
	}

	if pool == 0 || total.Sign() == 0 {
		l.pools[open] += pool
		return
	}
	if l.announced[epoch] != pool {
		l.t.Errorf("epoch %d: the node announced a pool of %d, its fees add up to %d", epoch, l.announced[epoch], pool)
	}

	settlement := ledgerSettlement{epoch: epoch, stakeMoved: l.stakeMoved(epoch), earned: make(map[string]uint64)}
	remainder := pool
	for validator, stake := range committee {
		share := portion(pool, weights[validator], total)
		remainder -= share
		settlement.earned[validator] = l.pay(validator, stake, share)
	}

	top := heaviest(weights)
	l.paid[top] += remainder
	settlement.earned[top] += remainder
	l.settled = append(l.settled, settlement)
}

// pay splits one validator's share with the delegators it had, and returns its own
// part. What delegated stake earned goes to the delegators, less the commission, and
// joins their positions; every rounding is the validator's.
func (l *rewardLedger) pay(validator string, stake *ledgerStake, share uint64) uint64 {
	all := new(big.Int).SetUint64(stake.total())
	own := share

	if delegated := stake.total() - stake.self; delegated > 0 {
		earned := share - portion(share, new(big.Int).SetUint64(stake.self), all)
		earned -= earned * ledgerCommissionPercent / 100

		for position, amount := range stake.positions {
			part := portion(earned, new(big.Int).SetUint64(amount), new(big.Int).SetUint64(delegated))
			own -= part
			if part > 0 {
				l.stakeOf(validator).positions[position] += part
			}
		}
	}

	l.paid[validator] += own
	return own
}

// stakeMoved reports whether any stake differs from the one an epoch opened with.
func (l *rewardLedger) stakeMoved(epoch uint64) bool {
	for validator, then := range l.committee[epoch] {
		if now := l.live[validator]; now == nil || now.self != then.self || now.total() != then.total() {
			return true
		}
	}

	return false
}

// stillCounted reports whether a validator had a vertex committed in the last rounds of
// the epoch that closed last.
func (l *rewardLedger) stillCounted(validator string) bool {
	for back := uint64(0); back < ledgerRecentRounds; back++ {
		if l.rounds[l.epoch-1][validator][l.epoch*l.epochLength-back] {
			return true
		}
	}

	return false
}

// dump logs what the ledger read and paid in every epoch, for a run that failed.
func (l *rewardLedger) dump() {
	earned := make(map[uint64]map[string]uint64)
	for _, s := range l.settled {
		earned[s.epoch] = s.earned
	}

	for epoch := uint64(0); epoch <= l.epoch; epoch++ {
		l.t.Logf("epoch %d: pool %d, paid %v", epoch, l.pools[epoch], earned[epoch] != nil)
		for validator, stake := range l.committee[epoch] {
			l.t.Logf("  %s: %d rounds, stake %d, delegated %d, earned %d", validator[:8],
				len(l.rounds[epoch][validator]), stake.self, stake.total()-stake.self, earned[epoch][validator])
		}
	}
}

// bonded returns the sum of every stake, delegated ones included.
func (l *rewardLedger) bonded() uint64 {
	var sum uint64
	for _, stake := range l.live {
		sum += stake.total()
	}

	return sum
}

// stakeOf returns a member's live stake, adding the member when it is new.
func (l *rewardLedger) stakeOf(validator string) *ledgerStake {
	if l.live[validator] == nil {
		l.live[validator] = &ledgerStake{}
	}
	if l.live[validator].positions == nil {
		l.live[validator].positions = make(map[string]uint64)
	}

	return l.live[validator]
}

// total returns the stake a validator weighs, delegations included.
func (s *ledgerStake) total() uint64 {
	sum := s.self
	for _, amount := range s.positions {
		sum += amount
	}

	return sum
}

// copyStakes returns a deep copy of a set of stakes.
func copyStakes(stakes map[string]*ledgerStake) map[string]*ledgerStake {
	out := make(map[string]*ledgerStake, len(stakes))
	for validator, stake := range stakes {
		positions := make(map[string]uint64, len(stake.positions))
		for position, amount := range stake.positions {
			positions[position] = amount
		}

		out[validator] = &ledgerStake{self: stake.self, positions: positions}
	}

	return out
}

// portion returns amount * part / whole, rounded down.
func portion(amount uint64, part, whole *big.Int) uint64 {
	product := new(big.Int).SetUint64(amount)
	product.Mul(product, part)

	return product.Quo(product, whole).Uint64()
}

// heaviest returns the validator with the greatest weight, the lowest key among equals.
func heaviest(weights map[string]*big.Int) string {
	validators := make([]string, 0, len(weights))
	for validator := range weights {
		validators = append(validators, validator)
	}
	slices.Sort(validators)

	best := validators[0]
	for _, validator := range validators[1:] {
		if weights[validator].Cmp(weights[best]) > 0 {
			best = validator
		}
	}

	return best
}

// attrString reads a string attribute, empty when absent.
func attrString(ev harness.Event, key string) string {
	s, _ := ev.Attrs[key].(string)
	return s
}

// attrAmount reads a numeric attribute, zero when absent.
func attrAmount(ev harness.Event, key string) uint64 {
	n, _ := ev.Attrs[key].(float64)
	return uint64(n)
}
