package consensus

import (
	"testing"

	"BluePods/internal/events"
)

// An epoch is paid by what was frozen when it opened, whatever became of it since. The
// histories of reward_history_test.go check it for stakes and delegations; these tests
// cover what they never do.

// TestRewards_DelegationBeforeTheFirstBoundaryEarns checks a delegation made while the
// founders were still bonding earns its part of the first epoch.
func TestRewards_DelegationBeforeTheFirstBoundaryEarns(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	dag.commissionBPS = 0
	validator, delegator := vals[0].pubKey, Hash{0xD1}
	coin := fundedCoin(t, store, Hash{0xE1}, delegator, 1000)

	if !dag.handleDelegate(buildDelegateTx(t, delegator, coin, validator, "delegate", 1000, true)) {
		t.Fatal("setup: delegation refused")
	}
	dag.freezeFounders(dag.validators)
	dag.transitionEpoch(10)
	fundReward(dag, store, vals, 0, 3000, 5)
	dag.transitionEpoch(20)

	if got, _ := dag.readDelegationAmount(DelegationID(delegator, validator), validator); got != 2000 {
		t.Errorf("a third of the stake holds %d, want its 1000 and a third of 3000", got)
	}
	requireValueConserved(t, dag, store)
}

// TestRewards_JailedSinceIsPaidForItsEpoch checks a validator jailed after an epoch opened
// is paid for it, and earns nothing of the next one.
func TestRewards_JailedSinceIsPaidForItsEpoch(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	dag.thermostat.AutoRestakeMille = 0

	dag.transitionEpoch(10)
	fundReward(dag, store, vals, 0, 1000, 5)
	fundReward(dag, store, vals, 2, 1000, 5)
	dag.validators.Jail(vals[1].pubKey)

	dag.transitionEpoch(20)
	if got := coinBalance(t, store, straddleRewardCoin(1)); got != 500 {
		t.Errorf("jailed after the epoch opened, it earned %d of it, want 500", got)
	}

	dag.transitionEpoch(30)
	dag.transitionEpoch(40)
	if got := coinBalance(t, store, straddleRewardCoin(1)); got != 500 {
		t.Errorf("jailed when the epoch opened, it holds %d, want its 500 and nothing more", got)
	}
	if got := coinBalance(t, store, straddleRewardCoin(0)); got != 1500 {
		t.Errorf("the other validator earned %d, want 500 then 1000", got)
	}
}

// TestRewards_MintFollowsTheFrozenStakes checks whether an epoch mints depends on the
// stakes it froze, and not on those of the moment it is paid.
func TestRewards_MintFollowsTheFrozenStakes(t *testing.T) {
	cases := []struct {
		name         string // name says what happened to the stake since
		frozen, live uint64 // frozen is the stake when the epoch opened, live the one when it is paid
		minted       bool   // minted says whether the epoch must mint
	}{
		{"withdrawn since", 1000, 0, true},
		{"bonded since", 0, 1000, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dag, store, vals := rewardsDAG(t, []uint64{c.frozen})
			dag.thermostat = thermostatParams{FloorRateMicro: 10_000, CeilingRateMicro: 10_000}
			store.SetTotalSupply(1_000_000)
			dag.transitionEpoch(10)
			dag.epochRoundsProduced[0] = map[Hash]uint64{vals[0].pubKey: 5}
			dag.validators.SetSelfStake(vals[0].pubKey, c.live)

			dag.transitionEpoch(20)

			if got := store.TotalSupply() > 1_000_000; got != c.minted {
				t.Errorf("minted: %v, want %v", got, c.minted)
			}
			if got := coinBalance(t, store, straddleRewardCoin(0)) > 0; got != c.minted {
				t.Errorf("paid: %v, want %v", got, c.minted)
			}
		})
	}
}

// TestRewards_EventCountsTheFrozenCommittee checks epoch.rewards.distributed counts the
// seats of the epoch it pays, not the members of the moment.
func TestRewards_EventCountsTheFrozenCommittee(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	dag.transitionEpoch(10)
	fundReward(dag, store, vals, 0, 1000, 5)
	dag.validators.Add(Hash{0x99}, "", [48]byte{})

	buf := captureEvents(t)
	dag.transitionEpoch(20)

	paid := eventsNamed(t, buf, events.EvRewardsDistributed)
	if len(paid) != 1 || paid[0]["validators"] != float64(2) {
		t.Errorf("events %v, want one that counts 2 validators", paid)
	}
}
