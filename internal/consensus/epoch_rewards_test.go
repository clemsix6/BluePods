package consensus

import (
	"math"
	"testing"

	"BluePods/internal/validators"
)

// rewardsDAG builds a DAG with one staked member per stake, each designating an empty
// reward coin, and its genesis committee frozen. The coin counters are seeded so the
// supply identity holds from the start.
func rewardsDAG(t *testing.T, stakes []uint64) (*DAG, *mockCoinStore, []testValidator) {
	t.Helper()

	vals, vs := newTestValidatorSet(len(stakes))
	store := newMockCoinStore()
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(10), WithListenerMode())
	t.Cleanup(func() { dag.Close() })

	params := DefaultFeeParams()
	dag.SetFeeSystem(store, &params, nil)

	for i, v := range vals {
		coin := straddleRewardCoin(i)
		store.SetObject(buildTestCoinObject(coin, 0, v.pubKey, 0))
		dag.validators.SetRewardCoin(v.pubKey, coin)
		dag.validators.SetSelfStake(v.pubKey, stakes[i])
	}

	store.SetTotalSupply(dag.totalBonded())
	freezeGenesis(dag)

	return dag, store, vals
}

// fundReward puts pool in an epoch's fee bucket and credits every validator the same
// number of rounds in it.
func fundReward(dag *DAG, store *mockCoinStore, vals []testValidator, epoch, pool, rounds uint64) {
	produced := make(map[Hash]uint64, len(vals))
	for _, v := range vals {
		produced[v.pubKey] = rounds
	}

	dag.epochRoundsProduced[epoch] = produced
	dag.epochFees[epoch] = pool
	store.SetTotalSupply(store.TotalSupply() + pool)
}

// fundedCoin creates a coin and counts it in the supply.
func fundedCoin(t *testing.T, store *mockCoinStore, id, owner Hash, balance uint64) Hash {
	t.Helper()

	store.SetObject(buildTestCoinObject(id, balance, owner, 0))
	store.SetTotalSupply(store.TotalSupply() + balance)
	store.AddCoins(balance)

	return id
}

// requireValueConserved checks that coins, stakes, and undistributed fees add up to the
// total supply.
func requireValueConserved(t *testing.T, dag *DAG, store *mockCoinStore) {
	t.Helper()

	sum := store.CoinsTotal() + dag.totalBonded() + dag.totalEpochFees()
	if sum != store.TotalSupply() {
		t.Fatalf("supply identity broken: coins %d + bonded %d + fees %d = %d, supply %d",
			store.CoinsTotal(), dag.totalBonded(), dag.totalEpochFees(), sum, store.TotalSupply())
	}
}

// TestRewards_LateStakeEarnsNothingOfThePast checks stake bonded after an epoch closed
// takes nothing of that epoch's reward.
func TestRewards_LateStakeEarnsNothingOfThePast(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1})
	honest, late := vals[0].pubKey, vals[1].pubKey
	purse := fundedCoin(t, store, Hash{0xBB}, late, 999_999)

	dag.transitionEpoch(10)
	fundReward(dag, store, vals, 0, 100_100, 10)

	if !dag.handleBond(buildStakeTx(t, late, purse, "bond", 999_999)) {
		t.Fatal("setup: bond refused")
	}
	dag.transitionEpoch(20)

	if got := coinBalance(t, store, straddleRewardCoin(1)); got != 100 {
		t.Errorf("one token of a thousand and one earned %d of 100100, want 100", got)
	}
	if got := coinBalance(t, store, straddleRewardCoin(0)); got != 100_000 {
		t.Errorf("validator %x earned %d, want 100000", honest[:4], got)
	}
	requireValueConserved(t, dag, store)
}

// TestRewards_UnbondedStakeKeepsWhatItEarned checks stake withdrawn after an epoch
// closed is still paid for it.
func TestRewards_UnbondedStakeKeepsWhatItEarned(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000})
	purse := fundedCoin(t, store, Hash{0xBB}, vals[1].pubKey, 0)

	dag.transitionEpoch(10)
	fundReward(dag, store, vals, 0, 1000, 10)

	if !dag.handleUnbond(buildStakeTx(t, vals[1].pubKey, purse, "unbond", 1000)) {
		t.Fatal("setup: unbond refused")
	}
	dag.transitionEpoch(20)

	if got := coinBalance(t, store, straddleRewardCoin(1)); got != 500 {
		t.Errorf("withdrawn stake earned %d for the epoch it secured, want 500", got)
	}
	if got := dag.validators.Get(vals[1].pubKey).SelfStake; got != 0 {
		t.Errorf("the settlement brought back %d of withdrawn stake", got)
	}
	requireValueConserved(t, dag, store)
}

// TestRewards_FollowFrozenDelegations checks an epoch's reward is split by the
// delegations in place when it opened: a late delegator earns nothing, one that
// withdrew since is still paid, in a position holding the reward alone.
func TestRewards_FollowFrozenDelegations(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000})
	dag.commissionBPS = 0
	validator := vals[0].pubKey
	early, late := Hash{0xD1}, Hash{0xD2}
	earlyCoin := fundedCoin(t, store, Hash{0xE1}, early, 1000)
	lateCoin := fundedCoin(t, store, Hash{0xE2}, late, 1000)

	if !dag.handleDelegate(buildDelegateTx(t, early, earlyCoin, validator, "delegate", 1000, true)) {
		t.Fatal("setup: delegation refused")
	}
	dag.transitionEpoch(10) // freezes epoch 1 with the early delegation
	dag.transitionEpoch(20)
	fundReward(dag, store, vals, 1, 1000, 10)

	if !dag.handleUndelegate(buildDelegateTx(t, early, earlyCoin, validator, "undelegate", 0, false)) {
		t.Fatal("setup: withdrawal refused")
	}
	if !dag.handleDelegate(buildDelegateTx(t, late, lateCoin, validator, "delegate", 1000, true)) {
		t.Fatal("setup: late delegation refused")
	}
	dag.transitionEpoch(30)

	if got, _ := dag.readDelegationAmount(DelegationID(early, validator), validator); got != 500 {
		t.Errorf("the withdrawn delegator holds %d, want the 500 it earned", got)
	}
	if got, _ := dag.readDelegationAmount(DelegationID(late, validator), validator); got != 1000 {
		t.Errorf("the late delegator holds %d, want its 1000 and nothing more", got)
	}
	requireValueConserved(t, dag, store)

	if !dag.handleUndelegate(buildDelegateTx(t, early, earlyCoin, validator, "undelegate", 0, false)) {
		t.Fatal("the reward of a withdrawn delegator cannot be withdrawn")
	}
	if got := coinBalance(t, store, earlyCoin); got != 1500 {
		t.Errorf("the withdrawn delegator ends with %d, want 1500", got)
	}
	requireValueConserved(t, dag, store)
}

// TestRewards_FrozenDelegationsSurviveRestartAndSync checks a node restarted, or synced
// from a snapshot, between the freeze and the settlement splits the reward alike.
func TestRewards_FrozenDelegationsSurviveRestartAndSync(t *testing.T) {
	db := newTestStorage(t)
	vals, vs := newTestValidatorSet(1)
	validator, delegator := vals[0].pubKey, Hash{0xD1}

	store := newMockCoinStore()
	store.SetObject(buildDelegationObject(delegator, validator, 300))
	source := New(db, vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	params := DefaultFeeParams()
	source.SetFeeSystem(store, &params, nil)
	source.validators.SetSelfStake(validator, 700)
	source.validators.AddDelegated(validator, 300)
	source.transitionEpoch(10)
	source.transitionEpoch(20)

	blob := source.encodeRegimeState()
	if err := db.SetBatch(source.epochStateKVs()); err != nil {
		t.Fatal(err)
	}
	source.Close()

	_, restartedSet := reuseSet(vals)
	restarted := New(db, restartedSet, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	t.Cleanup(func() { restarted.Close() })
	_, joinerSet := reuseSet(vals)
	joiner := New(newTestStorage(t), joinerSet, nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(10), WithListenerMode(), WithSyncedRegimeState(blob))
	t.Cleanup(func() { joiner.Close() })

	for name, dag := range map[string]*DAG{"restarted": restarted, "joiner": joiner} {
		for epoch, holders := range map[string]*ValidatorSet{"previous": dag.prevEpochHolders, "current": dag.epochHolders} {
			got := holders.Get(validator).Delegations
			if len(got) != 1 || got[0].Delegator != delegator || got[0].Amount != 300 {
				t.Errorf("%s node, %s epoch: frozen delegations = %v, want 300 from the delegator", name, epoch, got)
			}
		}
	}
}

// TestRewards_SharesAreExactAtAnyScale checks shares follow stake however large the
// amounts, up to a supply that fills the counter.
func TestRewards_SharesAreExactAtAnyScale(t *testing.T) {
	cases := []struct {
		name  string // name says what the amounts stand for
		small uint64 // small is a quarter of the total stake
		pool  uint64 // pool is the reward to split
	}{
		{"small amounts", 1, 1_000},
		{"test cluster amounts", 100_000_000_000, 1_000_000},
		{"largest amounts", math.MaxUint64 / 16, math.MaxUint64 / 4},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dag, store, vals := rewardsDAG(t, []uint64{c.small, 3 * c.small})
			dag.transitionEpoch(10)
			fundReward(dag, store, vals, 0, c.pool, 1000)
			dag.transitionEpoch(20)

			if got := coinBalance(t, store, straddleRewardCoin(0)); got != c.pool/4 {
				t.Errorf("a quarter of the stake earned %d of %d, want %d", got, c.pool, c.pool/4)
			}
			requireValueConserved(t, dag, store)
		})
	}
}

// TestSplitValidatorReward_ExactAtScale checks the split between a validator and its
// delegators stays proportional where the plain product would overflow.
func TestSplitValidatorReward_ExactAtScale(t *testing.T) {
	const unit = uint64(1) << 60

	validatorAmount, delegators := splitValidatorReward(8*unit, unit, 0, []validators.Delegation{
		{Delegator: Hash{1}, Amount: unit},
		{Delegator: Hash{2}, Amount: 2 * unit},
	})

	if validatorAmount != 2*unit || delegators[0].Amount != 2*unit || delegators[1].Amount != 4*unit {
		t.Errorf("split = %d, %d, %d, want 1:1:2 of the reward", validatorAmount, delegators[0].Amount, delegators[1].Amount)
	}
}

// TestLiveness_OneRoundCountsOnce checks two vertices of one producer and round earn
// one round, whether the same batch commits them or two do, and that another round or
// another producer still counts.
func TestLiveness_OneRoundCountsOnce(t *testing.T) {
	dag, _, vals := rewardsDAG(t, []uint64{100, 100})
	producer := vals[1]
	vertex := func(v testValidator, round uint64, salt byte) Hash {
		return addDagVertex(t, dag, v, round, []Hash{{salt}})
	}

	dag.applyBatch(7, []Hash{vertex(producer, 6, 1), vertex(producer, 7, 1), vertex(producer, 7, 2)})
	dag.applyBatch(8, []Hash{vertex(producer, 7, 3), vertex(vals[0], 7, 1)})

	if got := dag.epochRoundsProduced[0][producer.pubKey]; got != 2 {
		t.Errorf("two rounds produced, %d credited", got)
	}
	if got := dag.epochRoundsProduced[0][vals[0].pubKey]; got != 1 {
		t.Errorf("one round produced by the other validator, %d credited", got)
	}
}

// TestLiveness_SecondVertexAfterRestartOrSync checks the second vertex of a round adds
// nothing on a node that was restarted, or synced from a snapshot, between the two: its
// count must stay the one of its peers.
func TestLiveness_SecondVertexAfterRestartOrSync(t *testing.T) {
	db := newTestStorage(t)
	vals, vs := newTestValidatorSet(2)
	source := New(db, vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	source.applyBatch(7, []Hash{addDagVertex(t, source, vals[1], 7, []Hash{{0x01}})})
	source.round.Store(7)

	cut := source.ExportConsistentCut(100)
	cut.DBSnapshot.Close()
	if err := db.SetBatch(source.accumulatorKVs()); err != nil {
		t.Fatal(err)
	}
	source.Close()

	_, restartedSet := reuseSet(vals)
	restarted := New(db, restartedSet, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	t.Cleanup(func() { restarted.Close() })
	_, joinerSet := reuseSet(vals)
	joiner := New(newTestStorage(t), joinerSet, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10),
		WithListenerMode(), WithImportData(cut.Vertices, nil), WithSyncedRegimeState(cut.Regime))
	t.Cleanup(func() { joiner.Close() })

	for name, dag := range map[string]*DAG{"restarted": restarted, "joiner": joiner} {
		dag.applyBatch(8, []Hash{addDagVertex(t, dag, vals[1], 7, []Hash{{0x02}})})
		if got := dag.epochRoundsProduced[0][vals[1].pubKey]; got != 1 {
			t.Errorf("%s node: one round produced, %d credited", name, got)
		}
	}
}

// countedReads is a coin store that counts how many times the delegations are read.
type countedReads struct {
	*mockCoinStore
	reads int // reads is the number of enumerations so far
}

// Delegations counts the read and returns the positions.
func (c *countedReads) Delegations() map[Hash][]validators.Delegation {
	c.reads++
	return c.mockCoinStore.Delegations()
}

// TestFreeze_ReadsDelegationsOnce checks a boundary reads the delegations once however
// many validators have some, since each read goes through every object of the node, and
// not at all when none has.
func TestFreeze_ReadsDelegationsOnce(t *testing.T) {
	dag, store, vals := rewardsDAG(t, []uint64{1000, 1000, 1000})
	counted := &countedReads{mockCoinStore: store}
	dag.delegations = counted

	dag.transitionEpoch(10)
	if counted.reads != 0 {
		t.Errorf("%d reads without any delegation, want none", counted.reads)
	}

	for i, v := range vals {
		delegator := Hash{0xD0, byte(i)}
		coin := fundedCoin(t, store, Hash{0xE0, byte(i)}, delegator, 100)
		if !dag.handleDelegate(buildDelegateTx(t, delegator, coin, v.pubKey, "delegate", 100, true)) {
			t.Fatal("setup: delegation refused")
		}
	}
	dag.transitionEpoch(20)
	if counted.reads != 1 {
		t.Errorf("%d reads at one boundary, want 1", counted.reads)
	}
	for _, v := range vals {
		if got := dag.EpochHolders().Get(v.pubKey).Delegations; len(got) != 1 || got[0].Amount != 100 {
			t.Errorf("validator %x froze %v, want its own delegator with 100", v.pubKey[:4], got)
		}
	}
}

// TestEpochStateDecoders_IgnoreTheAnnouncedCount checks a count the bytes do not back is
// refused before it sizes anything: this state also comes from a peer.
func TestEpochStateDecoders_IgnoreTheAnnouncedCount(t *testing.T) {
	hostile := []byte{0xFF, 0xFF, 0xFF, 0xFF}

	if _, _, ok := decodeDelegations(hostile); ok {
		t.Error("a delegation list with no record was accepted")
	}
	if got := decodePerEpochCounters(hostile); got != nil {
		t.Errorf("counters decoded from no record: %v", got)
	}
	if got := decodeLiveValidators(hostile); len(got) != 0 {
		t.Errorf("validators decoded from no record: %v", got)
	}

	list := appendDelegations(nil, []validators.Delegation{{Delegator: Hash{1}, Amount: 5}, {Delegator: Hash{2}, Amount: 6}})
	if _, _, ok := decodeDelegations(list[:len(list)-1]); ok {
		t.Error("a truncated delegation list was accepted")
	}
	if got, n, ok := decodeDelegations(append(list, 0xEE)); !ok || n != len(list) || len(got) != 2 || got[1].Amount != 6 {
		t.Errorf("decoded %v over %d bytes (%v), want both records over %d", got, n, ok, len(list))
	}
}
