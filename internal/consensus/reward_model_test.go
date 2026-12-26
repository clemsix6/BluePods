package consensus

import (
	"bytes"
	"maps"
	"math/big"
	"slices"
)

// The staking and reward rules of the whitepaper, written a second time: as plainly as
// possible, and without the node's own functions, so that each checks the other over the
// histories of reward_history_test.go.

// modelStake is what stands behind one validator.
type modelStake struct {
	self      uint64          // self is the validator's own stake
	positions map[Hash]uint64 // positions holds the amount of each delegator
}

// delegated returns the sum of the positions.
func (s *modelStake) delegated() uint64 {
	var sum uint64
	for _, amount := range s.positions {
		sum += amount
	}

	return sum
}

// rewardModel is the state the rules act on.
type rewardModel struct {
	epochLength  uint64 // epochLength is the number of rounds in an epoch
	maxChurn     int    // maxChurn caps the seats lost at one boundary, zero for no cap
	restakeMille uint64 // restakeMille is the part of a validator's reward added to its stake

	epoch   uint64                              // epoch is the open epoch
	members map[Hash]*modelStake                // members holds the live stake of each validator
	rewards map[Hash]uint64                     // rewards holds the balance of each designated reward coin
	purses  map[Hash]uint64                     // purses holds the balance of the coin each participant spends from
	leaving map[Hash]bool                       // leaving holds the validators that asked to leave
	seats   map[uint64]map[Hash]*modelStake     // seats holds the committee and stakes frozen for each epoch
	rounds  map[uint64]map[Hash]map[uint64]bool // rounds holds the rounds each validator produced, by epoch
	pools   map[uint64]uint64                   // pools holds the fees of each epoch not yet paid
	paid    int                                 // paid counts the epochs whose pool was distributed
}

// newRewardModel returns a model with no member yet.
func newRewardModel(epochLength uint64, maxChurn int, restakeMille uint64) *rewardModel {
	return &rewardModel{
		epochLength: epochLength, maxChurn: maxChurn, restakeMille: restakeMille,
		members: map[Hash]*modelStake{}, rewards: map[Hash]uint64{}, purses: map[Hash]uint64{},
		leaving: map[Hash]bool{}, seats: map[uint64]map[Hash]*modelStake{},
		rounds: map[uint64]map[Hash]map[uint64]bool{}, pools: map[uint64]uint64{},
	}
}

// epochOf returns the epoch a round belongs to: a boundary round closes its epoch.
func (m *rewardModel) epochOf(round uint64) uint64 {
	return (round - 1) / m.epochLength
}

// produce records that a validator produced a round, however many vertices it signed.
func (m *rewardModel) produce(validator Hash, round uint64) {
	epoch := m.epochOf(round)
	if m.rounds[epoch] == nil {
		m.rounds[epoch] = map[Hash]map[uint64]bool{}
	}
	if m.rounds[epoch][validator] == nil {
		m.rounds[epoch][validator] = map[uint64]bool{}
	}

	m.rounds[epoch][validator][round] = true
}

// apply runs one operation and reports whether the rules accept it.
func (m *rewardModel) apply(op historyOp, round uint64) bool {
	switch op.kind {
	case opLeave:
		m.leaving[op.validator] = true
		return true
	case opSpend:
		return m.pay(op.actor, op.amount, func() { m.pools[m.epochOf(round)] += op.amount })
	}

	member := m.members[op.validator]
	if member == nil {
		return false
	}

	switch op.kind {
	case opBond:
		return m.pay(op.actor, op.amount, func() { member.self += op.amount })
	case opUnbond:
		if member.self < op.amount {
			return false
		}
		member.self -= op.amount
		m.purses[op.actor] += op.amount
		return true
	case opDelegate:
		return !m.leaving[op.validator] && m.pay(op.actor, op.amount, func() { member.positions[op.actor] += op.amount })
	default:
		position, held := member.positions[op.actor]
		m.purses[op.actor] += position
		delete(member.positions, op.actor)
		return held
	}
}

// pay takes amount from a participant's purse and calls to, or refuses.
func (m *rewardModel) pay(from Hash, amount uint64, to func()) bool {
	if m.purses[from] < amount {
		return false
	}

	m.purses[from] -= amount
	to()

	return true
}

// boundary closes the open epoch: the previous one is paid, the departures it was the
// last epoch of are completed, and the next committee is frozen.
func (m *rewardModel) boundary() {
	closing := m.epoch
	if closing > 0 {
		m.settle(closing - 1)
	}

	m.completeDepartures(m.seats[closing])
	losing := m.losingTheirSeat(m.seats[closing])

	m.epoch++
	m.seats[m.epoch] = map[Hash]*modelStake{}
	for validator := range m.members {
		if !losing[validator] {
			m.freeze(validator)
		}
	}
}

// freeze gives a validator a seat in the open epoch, with its stake of the moment.
func (m *rewardModel) freeze(validator Hash) {
	live := m.members[validator]
	m.seats[m.epoch][validator] = &modelStake{self: live.self, positions: maps.Clone(live.positions)}
}

// completeDepartures returns the stake of the leavers that held no seat in the closing
// epoch, once no delegator is behind them and they have a coin to receive it.
func (m *rewardModel) completeDepartures(closing map[Hash]*modelStake) {
	for validator := range maps.Clone(m.leaving) {
		member := m.members[validator]
		_, hasCoin := m.rewards[validator]
		if closing[validator] != nil || (member != nil && (len(member.positions) > 0 || (member.self > 0 && !hasCoin))) {
			continue
		}

		if member != nil && hasCoin {
			m.rewards[validator] += member.self
		}
		delete(m.members, validator)
		delete(m.leaving, validator)
	}
}

// losingTheirSeat returns the leavers the next committee goes without: those already
// out, and those the cap lets out at this boundary, lowest key first.
func (m *rewardModel) losingTheirSeat(closing map[Hash]*modelStake) map[Hash]bool {
	losing := map[Hash]bool{}
	seated := 0

	for _, validator := range ascending(m.leaving) {
		if closing[validator] == nil {
			losing[validator] = true
			continue
		}

		if m.maxChurn == 0 || seated < m.maxChurn {
			losing[validator] = true
			seated++
		}
	}

	return losing
}

// settle pays an epoch's pool by the stakes frozen for it times the rounds produced. A
// pool nobody earned joins the next epoch's.
func (m *rewardModel) settle(epoch uint64) {
	pool, seats := m.pools[epoch], m.seats[epoch]
	delete(m.pools, epoch)

	weights, total, top := m.weigh(epoch)
	if pool == 0 || total.Sign() == 0 {
		m.pools[epoch+1] += pool
		return
	}

	m.paid++
	left := pool
	for validator, frozen := range seats {
		share := portion(pool, weights[validator], total)
		m.payShare(validator, frozen, share)
		left -= share
	}

	if _, hasCoin := m.rewards[top]; hasCoin {
		m.rewards[top] += left
	} else {
		m.pools[epoch+1] += left
	}
}

// weigh returns the weight of each seat of an epoch, their sum, and the heaviest seat,
// the lowest key among equals.
func (m *rewardModel) weigh(epoch uint64) (weights map[Hash]*big.Int, total *big.Int, top Hash) {
	weights, total = map[Hash]*big.Int{}, new(big.Int)
	heaviest := new(big.Int)

	for _, validator := range ascending(m.seats[epoch]) {
		frozen := m.seats[epoch][validator]
		produced := uint64(len(m.rounds[epoch][validator]))

		weight := new(big.Int).Mul(whole(frozen.self+frozen.delegated()), whole(produced))
		if weight.Cmp(heaviest) > 0 {
			heaviest, top = weight, validator
		}
		weights[validator] = weight
		total.Add(total, weight)
	}

	return weights, total, top
}

// payShare splits a validator's share: the part its delegators' frozen stake earned, less
// a tenth, compounds in their positions, the rest is the validator's.
func (m *rewardModel) payShare(validator Hash, frozen *modelStake, share uint64) {
	member, own := m.members[validator], share

	if delegated := frozen.delegated(); delegated > 0 {
		earned := share - portion(share, whole(frozen.self), whole(frozen.self+delegated))
		earned -= portion(earned, whole(1), whole(10))

		for delegator, amount := range frozen.positions {
			if part := portion(earned, whole(amount), whole(delegated)); part > 0 {
				member.positions[delegator] += part
				own -= part
			}
		}
	}

	if _, hasCoin := m.rewards[validator]; !hasCoin {
		member.self += own
		return
	}

	restaked := portion(own, whole(m.restakeMille), whole(1000))
	member.self += restaked
	m.rewards[validator] += own - restaked
}

// portion returns amount × part / total, rounded down.
func portion(amount uint64, part, total *big.Int) uint64 {
	product := new(big.Int).Mul(whole(amount), part)

	return product.Quo(product, total).Uint64()
}

// whole returns n as an integer without a limit.
func whole(n uint64) *big.Int {
	return new(big.Int).SetUint64(n)
}

// ascending returns the keys of m, lowest first.
func ascending[V any](m map[Hash]V) []Hash {
	return slices.SortedFunc(maps.Keys(m), func(a, b Hash) int { return bytes.Compare(a[:], b[:]) })
}
