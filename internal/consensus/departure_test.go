package consensus

import (
	"testing"

	"BluePods/internal/types"
)

// TestDeparture_TakesNoNewDelegation checks nobody can hold back a departure by
// delegating to the leaver, before it loses its seat or after, and that the coin of the
// refused delegation is untouched.
func TestDeparture_TakesNoNewDelegation(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	leaver, stranger := vals[1].pubKey, Hash{0xD1}
	coin := fundedCoin(t, store, Hash{0xE1}, stranger, 10)
	delegate := func() bool {
		return dag.handleDelegate(buildDelegateTx(t, stranger, coin, leaver, "delegate", 1, true))
	}

	dag.pendingRemovals[leaver] = true
	if delegate() {
		t.Error("a delegation to a leaving validator that still has its seat was accepted")
	}
	dag.transitionEpoch(10)
	if delegate() {
		t.Error("a delegation to a validator that has lost its seat was accepted")
	}
	dag.transitionEpoch(20)

	if dag.validators.Contains(leaver) {
		t.Error("the departure was held back")
	}
	if got := coinBalance(t, store, coin); got != 10 {
		t.Errorf("the stranger's coin holds %d, want its 10", got)
	}
	requireValueConserved(t, dag, store)
}

// TestDeparture_RefusesANewRegistration checks a validator cannot register again until
// it is forgotten, and can from then on.
func TestDeparture_RefusesANewRegistration(t *testing.T) {
	dag, _, vals := rewardsDAG(t, []uint64{1000, 1000})
	leaver := vals[1].pubKey
	atx := buildRegisterATXWithReward(t, leaver, testSystemPod, "127.0.0.1:9000", straddleRewardCoin(0))
	register := func() string {
		return dag.handleRegisterValidator(types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil), 11)
	}

	dag.pendingRemovals[leaver] = true
	if got := register(); got != reasonValidatorLeaving {
		t.Errorf("registration with the seat still held: %q, want %q", got, reasonValidatorLeaving)
	}
	dag.transitionEpoch(10)
	if got := register(); got != reasonValidatorLeaving {
		t.Errorf("registration between the two boundaries: %q, want %q", got, reasonValidatorLeaving)
	}
	if got := dag.validators.Get(leaver).RewardCoin; got != straddleRewardCoin(1) {
		t.Errorf("a refused registration moved the reward coin to %x", got[:4])
	}

	dag.transitionEpoch(20)
	if got := register(); got != "" || !dag.validators.Contains(leaver) {
		t.Errorf("registration once forgotten: %q, member %v", got, dag.validators.Contains(leaver))
	}
}

// TestDeparture_WithoutARewardCoinEndsByUnbonding checks a leaver that designated no
// reward coin, and can no longer register to name one, still gets out with its stake.
func TestDeparture_WithoutARewardCoinEndsByUnbonding(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	leaver := vals[1].pubKey
	dag.validators.SetRewardCoin(leaver, Hash{})
	purse := fundedCoin(t, store, Hash{0xE1}, leaver, 0)

	dag.pendingRemovals[leaver] = true
	for round := uint64(10); round <= 30; round += 10 {
		dag.transitionEpoch(round)
	}
	if !dag.validators.Contains(leaver) {
		t.Fatal("the leaver was forgotten with its stake")
	}

	if !dag.handleUnbond(buildStakeTx(t, leaver, purse, "unbond", 1000)) {
		t.Fatal("a leaver cannot withdraw its stake")
	}
	dag.transitionEpoch(40)

	if dag.validators.Contains(leaver) {
		t.Error("the leaver is still a member with nothing left to return")
	}
	if got := coinBalance(t, store, purse); got != 1000 {
		t.Errorf("the leaver got %d back, want 1000", got)
	}
	requireValueConserved(t, dag, store)
}
