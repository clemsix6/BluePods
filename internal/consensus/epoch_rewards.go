package consensus

import (
	"bytes"
	"math/big"
	"slices"

	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/validators"
)

// settleDeferredEpoch mints and distributes the rewards of the epoch that closed one
// boundary ago (currentEpoch-1, before the pending increment). By now the commit cursor
// is a full epoch length past that epoch's last round, so every node has committed all
// of its vertices and its liveness/fee bucket is complete and identical everywhere —
// which is what makes the settlement insensitive to the per-node commit-vs-skip timing
// at the boundary. The genesis epoch (currentEpoch 0) has no earlier epoch to settle.
//
// The thermostat runs here too, so an epoch's rate adjustment and mint happen together
// with its distribution. Any share the pool could not credit anywhere folds into the
// current, still-open epoch's bucket so it stays accounted in total_supply rather than
// vanishing. Removing the settled epoch's buckets keeps the maps bounded to the one or
// two epochs still in flight. The caller holds commitMu, and has not yet replaced
// prevEpochHolders: it is the committee frozen for the epoch being settled.
func (d *DAG) settleDeferredEpoch() {
	if d.currentEpoch == 0 {
		return
	}

	epoch := d.currentEpoch - 1
	holders := d.prevEpochHolders

	// Mint only when the settled epoch has reward weight; the rate still adjusts either
	// way, exactly as an at-boundary settlement did.
	distributable := totalRewardWeight(holders, d.epochRoundsProduced[epoch]).Sign() > 0
	issuance := d.runThermostat(distributable)
	leftover := d.distributeEpochRewards(epoch, holders, issuance)

	delete(d.epochFees, epoch)
	delete(d.epochRoundsProduced, epoch)

	if leftover > 0 {
		d.epochFees[d.currentEpoch] = safeAdd(d.epochFees[d.currentEpoch], leftover)
	}
}

// rewardWeight returns a validator's epoch reward weight: effective_stake ×
// liveness, where liveness is the validator's rounds produced in the settled epoch
// (one vertex per round, so equivocation cannot double it), read from that epoch's
// produced bucket. A jailed or zero-stake validator, or one that produced no rounds,
// has zero weight. Shares are this weight over the total weight, so no epoch-wide
// round denominator is needed. The product is exact: a capped one would level the
// weights of large stakes and hand their shares to the remainder.
func rewardWeight(v *ValidatorInfo, produced map[Hash]uint64) *big.Int {
	stake := new(big.Int).SetUint64(EffectiveStake(v))

	return stake.Mul(stake, new(big.Int).SetUint64(produced[v.Pubkey]))
}

// totalRewardWeight sums the reward weights of an epoch's frozen committee. It is the
// EXACT denominator reward distribution uses, so minting only when it is positive
// guarantees the pool is distributable (it covers the edge where producers have zero
// stake while stakers produced zero rounds). A nil bucket (an epoch with no committed
// production) or a nil committee weighs nothing.
func totalRewardWeight(holders *ValidatorSet, produced map[Hash]uint64) *big.Int {
	total := new(big.Int)
	if holders == nil {
		return total
	}

	for _, v := range holders.All() {
		total.Add(total, rewardWeight(v, produced))
	}

	return total
}

// distributeEpochRewards credits epoch E's reward pool (E's pooled fees + issuance) to
// validators in full. Each validator's share is effective_stake × E's liveness over
// the total weight; the share is split with its delegators (creditDelegators) and
// its own portion is auto-restaked and credited liquid (creditValidatorReward).
// The integer-division remainder goes to the deterministic top-weight validator so
// the whole pool lands in coins/stake (sum credited == pool, no orphaned tokens).
//
// holders is the committee frozen for epoch E, and every stake that counts here,
// delegations included, is the one it froze. Stake that arrived later did not secure
// the epoch, and stake that left since did.
//
// It returns the leftover amount that could not be credited anywhere (no fee
// system wired, no reward weight to distribute to, or an uncreditable remainder
// recipient), so the caller carries it into an open pool instead of losing it: the
// epoch reward pool must never silently vanish.
func (d *DAG) distributeEpochRewards(epoch uint64, holders *ValidatorSet, issuance uint64) (leftover uint64) {
	produced := d.epochRoundsProduced[epoch]
	pool := safeAdd(d.epochFees[epoch], issuance)

	if d.coinStore == nil {
		return pool // nowhere to credit it: carry the whole pool forward
	}

	totalWeight := totalRewardWeight(holders, produced)
	if pool == 0 || totalWeight.Sign() == 0 {
		return pool // no reward weight: carry the whole pool forward (harmless if 0)
	}

	d.mustFeeParams() // fail loud: see mustFeeParams; nothing is actually credited below without a governed schedule backing it

	vals := holders.All()

	var distributed uint64
	for _, v := range vals {
		distributed += d.creditShare(v, poolShare(pool, rewardWeight(v, produced), totalWeight))
	}

	distributed += d.creditRemainder(pickRemainderRecipient(vals, produced), pool-distributed)

	events.RewardsDistributed(epoch, pool, len(vals))

	return pool - distributed
}

// poolShare returns the part of pool that weight earns out of totalWeight, rounded
// down. totalWeight must be positive and at least weight, so the share fits the pool.
func poolShare(pool uint64, weight, totalWeight *big.Int) uint64 {
	share := new(big.Int).SetUint64(pool)
	share.Mul(share, weight)

	return share.Quo(share, totalWeight).Uint64()
}

// creditShare credits one validator's epoch share: it splits the share with the
// delegators frozen behind the validator, credits each one's position, then credits
// the validator's own portion (auto-restake + liquid). It returns the total moved
// into coins/stake for this validator.
func (d *DAG) creditShare(v *ValidatorInfo, share uint64) uint64 {
	validatorAmount, delegatorPayouts := splitValidatorReward(share, v.SelfStake, d.commissionBPS, v.Delegations)

	return d.creditDelegators(delegatorPayouts, v.Pubkey) +
		d.creditValidatorReward(v.Pubkey, validatorAmount)
}

// pickRemainderRecipient returns the pubkey of the validator with the greatest
// reward weight, breaking ties by the lower pubkey bytes, so the remainder is
// awarded deterministically across all nodes. It returns the zero hash when no
// validator has positive weight (the caller distributes nothing in that case).
func pickRemainderRecipient(vals []*ValidatorInfo, produced map[Hash]uint64) Hash {
	var best Hash
	bestWeight := new(big.Int)

	for _, v := range vals {
		weight := rewardWeight(v, produced)
		if weight.Sign() == 0 {
			continue
		}

		order := weight.Cmp(bestWeight)
		if order > 0 || (order == 0 && bytes.Compare(v.Pubkey[:], best[:]) < 0) {
			best, bestWeight = v.Pubkey, weight
		}
	}

	return best
}

// creditDelegators compounds each delegator's reward into its stake position: the
// position's amount and the validator's delegated total both rise by the allotted
// reward, so it is returned with the principal on undelegate (spec §2). It returns
// the total credited. A position whose amount cannot be raised is logged and
// skipped (its tokens flow to the remainder recipient), so it never fails the
// epoch. The reward compounds into stake rather than a liquid coin because the
// protocol tracks the delegator only by its position, not by a payout coin.
func (d *DAG) creditDelegators(payouts []validators.Delegation, validator Hash) uint64 {
	var credited uint64
	for _, del := range payouts {
		if !d.compoundDelegation(del.Delegator, validator, del.Amount) {
			continue
		}
		credited += del.Amount
	}

	return credited
}

// compoundDelegation raises a delegation position's amount and the validator's
// delegated total by reward, persisting the rebuilt position. A delegator that
// withdrew after the epoch it is paid for gets its position back, holding the reward
// alone: the stake it had frozen earned it. It returns false (a no-op) when the
// reward is zero or the validator is unknown.
func (d *DAG) compoundDelegation(delegator, validator Hash, reward uint64) bool {
	if reward == 0 || !d.validators.AddDelegated(validator, reward) {
		return false
	}

	current, _ := d.readDelegationAmount(DelegationID(delegator, validator), validator) // zero without a position
	d.coinStore.SetObject(buildDelegationObject(delegator, validator, safeAdd(current, reward)))

	return true
}

// creditValidatorReward credits a validator's own portion of its share: a
// fraction is auto-restaked into its self-stake and the rest is credited liquid to
// its reward coin. It returns the total moved into stake/coin. Both the stake to
// raise and the coin to credit are the validator's live ones: the frozen record says
// what was earned, not where it goes.
//
// A validator that designates no reward coin cannot receive a liquid credit, so
// its WHOLE portion compounds into self-stake instead of being skipped and left
// to fold into the carried-over pool. That closes the fairness/liveness gap of a
// coinless validator never being paid its share while the amount sits deferred in
// the pool indefinitely: a set member always has a self-stake to receive it, and
// it is recovered on unbond or deregistration once a coin is designated (the same
// coinless-to-stake path the deregistration boundary already uses). The decision
// is deterministic and network-uniform — every node carries the same self-stake
// and reward coin for the validator, so all nodes compound or credit alike.
func (d *DAG) creditValidatorReward(pubkey Hash, amount uint64) uint64 {
	live := d.validators.Get(pubkey)
	if live == nil || amount == 0 {
		return 0
	}

	if live.RewardCoin == (Hash{}) {
		d.validators.SetSelfStake(pubkey, safeAdd(live.SelfStake, amount))
		return amount
	}

	restake := mulDiv(amount, d.thermostat.AutoRestakeMille, milleMax)
	liquid := amount - restake

	if restake > 0 {
		d.validators.SetSelfStake(pubkey, safeAdd(live.SelfStake, restake))
	}

	if err := creditCoin(d.coinStore, live.RewardCoin, liquid); err != nil {
		logger.Warn("validator reward credit failed", "error", err)
		return restake
	}

	return restake + liquid
}

// creditRemainder credits the undistributed remainder to the top-weight
// validator's reward coin so the full pool lands in coins. It returns the
// credited amount: the whole remainder when credited, 0 when the remainder is
// zero or the recipient designates no reward coin — the caller carries an
// uncredited remainder forward into the next epoch's pool rather than losing it.
func (d *DAG) creditRemainder(top Hash, remainder uint64) uint64 {
	if remainder == 0 {
		return 0
	}

	info := d.validators.Get(top)
	if info == nil || info.RewardCoin == (Hash{}) {
		logger.Warn("remainder undistributable; no reward coin on top validator", "remainder", remainder)
		return 0
	}

	if err := creditCoin(d.coinStore, info.RewardCoin, remainder); err != nil {
		logger.Warn("remainder credit failed", "error", err)
		return 0
	}

	return remainder
}

// freezeHolders returns a frozen copy of vals, each with the positions delegated to
// it, so the epoch's rewards can later be split by the stakes that were in place when
// it opened. The caller holds commitMu.
func (d *DAG) freezeHolders(vals []*ValidatorInfo) *ValidatorSet {
	positions := d.delegationsBehind(vals)
	frozen := NewValidatorSet(nil)

	for _, v := range vals {
		frozen.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
		frozen.SetDelegations(v.Pubkey, positions[v.Pubkey])
	}

	return frozen
}

// delegationsBehind reads the delegation positions grouped by validator. The read goes
// through every object the node holds, so one serves all of vals, and it is skipped
// when none has a delegator or no enumerator is wired (some unit tests).
func (d *DAG) delegationsBehind(vals []*ValidatorInfo) map[Hash][]validators.Delegation {
	delegated := slices.ContainsFunc(vals, func(v *ValidatorInfo) bool { return v.DelegatedTotal > 0 })
	if !delegated || d.delegations == nil {
		return nil
	}

	return d.delegations.Delegations()
}
