package consensus

import (
	"BluePods/internal/events"
	"BluePods/internal/logger"
)

// A departure takes two boundaries, because an epoch's rewards are settled one
// boundary after it closes. At the first the validator loses its holder seat, so it
// neither stores nor weighs in a quorum any more, but it stays a member: its last
// epoch of work is not paid yet. At the second that epoch is settled, its stake goes
// back to it and the member is forgotten.

// forgetDeparted completes the departures whose every epoch is paid: the members that
// asked to leave and held no seat in the epoch now closing. It runs right after the
// settlement, while epochHolders still names that epoch's committee. It is not subject
// to churn limiting: these members left the committee at an earlier boundary.
func (d *DAG) forgetDeparted() {
	for _, pubkey := range sortedMemberKeys(d.pendingRemovals) {
		if d.epochHolders.Contains(pubkey) {
			continue // still seated: the epoch now closing is settled at the next boundary
		}

		if d.hasBondedDelegations(pubkey) {
			continue // delegated stake still bonded: keep it in total_bonded, retry next boundary
		}

		if !d.returnDeregisteredStake(pubkey) {
			continue // bond has no coin to return to: keep it bonded, retry next boundary
		}

		d.validators.Remove(pubkey)
		delete(d.pendingRemovals, pubkey)

		logger.Info("departed validator forgotten at epoch boundary",
			"pubkey_prefix", pubkey[:4],
		)
	}
}

// churnLimitedRemovals returns the seated validators that lose their seat at this
// boundary: every one that asked to leave, up to maxChurnPerEpoch. The rest keep
// their seat for one more epoch. Pubkey order makes the choice identical on every
// node. The caller has not yet replaced epochHolders.
func (d *DAG) churnLimitedRemovals() []Hash {
	var leaving []Hash

	for _, pubkey := range sortedMemberKeys(d.pendingRemovals) {
		if d.maxChurnPerEpoch > 0 && len(leaving) >= d.maxChurnPerEpoch {
			break
		}

		if d.epochHolders.Contains(pubkey) {
			leaving = append(leaving, pubkey)
		}
	}

	return leaving
}

// leavingMembers returns the members the incoming epoch must not seat: every one that
// asked to leave, except those churn limiting holds in their seat. A member without a
// seat stays out whatever still delays its stake, or it would come back at each
// boundary until its delegators withdraw. The caller has not yet replaced epochHolders.
func (d *DAG) leavingMembers() map[Hash]bool {
	leaving := make(map[Hash]bool, len(d.pendingRemovals))
	for _, pubkey := range d.churnLimitedRemovals() {
		leaving[pubkey] = true
	}

	for pubkey := range d.pendingRemovals {
		if !d.epochHolders.Contains(pubkey) {
			leaving[pubkey] = true
		}
	}

	return leaving
}

// hasBondedDelegations reports whether a validator pending removal still carries
// delegated stake bonded behind it. Its delegated total is capital its delegators
// own, counted in total_bonded; removing the validator drops that total from the
// active set while returnDeregisteredStake only recredits the self-stake, so the
// supply identity coins_total + total_bonded + deposits + fees_in_flight ==
// total_supply would turn deflationary by exactly the delegated amount. The removal
// is therefore deferred until every delegator has withdrawn its position through
// undelegate (the normal bonded→coins path), leaving only the self-stake to
// re-home. It reads the committed DelegatedTotal, identical on every node, so the
// deferral is network-uniform — the same liveness-for-supply-safety tradeoff the
// self-stake refusal makes when a departing validator has no coin for its bond.
func (d *DAG) hasBondedDelegations(pubkey Hash) bool {
	info := d.validators.Get(pubkey)
	return info != nil && info.DelegatedTotal > 0
}

// returnDeregisteredStake returns a departing validator's self-stake principal to
// its reward coin as the boundary removes it from the active set, mirroring a full
// unbond (a coin credit plus an event) performed automatically at deregistration.
// The self-stake is the part of the validator's effective stake it bonded itself;
// the delegated remainder stays with the delegation positions their delegators own
// and is withdrawn through undelegate, so only the self-stake is re-homed here.
//
// It reports whether the removal may proceed: true when the principal is credited
// (or there is nothing to credit), false when the validator designates no reward
// coin or the credit fails, in which case the caller keeps the validator bonded so
// no bond is ever released from total_bonded without landing in coins_total. That
// keeps the protocol supply identity exact: coins_total grows by exactly the
// self-stake that leaves total_bonded.
//
// The decision is deterministic and network-uniform: every node carries the same
// reward coin and self-stake for the validator, so all nodes credit or refuse
// alike. Refusal defers the departure to a later boundary (a liveness cost paid to
// keep supply safety absolute), the same shape the reward split uses when a
// validator has no coin to receive its liquid share.
func (d *DAG) returnDeregisteredStake(pubkey Hash) bool {
	principal := releasedSelfStake(d.validators.Get(pubkey))
	if principal == 0 {
		return true // nothing left total_bonded (zero or jailed stake): remove freely
	}

	info := d.validators.Get(pubkey)
	if d.coinStore == nil || info.RewardCoin == (Hash{}) {
		logger.Warn("deregistration deferred; validator has no reward coin for its bond",
			"pubkey_prefix", pubkey[:4], "principal", principal)
		return false
	}

	if err := creditCoin(d.coinStore, info.RewardCoin, principal); err != nil {
		logger.Warn("deregistration bond credit failed; keeping validator bonded",
			"error", err)
		return false
	}

	events.StakeReleased(pubkey, info.RewardCoin, principal)
	return true
}

// releasedSelfStake returns the self-stake principal that leaves total_bonded when
// v is removed from the active set: the validator's own bonded self-stake, or zero
// for a nil or jailed validator (a jailed validator already carries zero effective
// stake, so its removal drops nothing from total_bonded and returns nothing).
func releasedSelfStake(v *ValidatorInfo) uint64 {
	if v == nil || v.Jailed {
		return 0
	}

	return v.SelfStake
}
