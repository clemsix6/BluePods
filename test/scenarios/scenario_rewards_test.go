package scenarios

import (
	"encoding/hex"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// rewardsScenarioSize is the validator count for TestScenarioRewards.
	rewardsScenarioSize = 5

	// rewardsEpochLength leaves each epoch long enough for the few transactions a
	// step sends, and short enough to cross several.
	rewardsEpochLength = 50

	// rewardsSplits is how many fee-paying transactions a step sends.
	rewardsSplits = 3

	// movedStake is what one validator withdraws, more than half of the stake the
	// setup bonds, so that a reward computed on the wrong stake is far off.
	movedStake = uint64(60_000_000_000)

	// movedDelegation is the part of it delegated to another validator.
	movedDelegation = uint64(40_000_000_000)
)

// rewardReading is what the chain holds at the opening of an epoch, beside what the
// ledger says it should hold.
type rewardReading struct {
	balances map[string]uint64 // balances holds each validator's reward coin balance
	bonded   uint64            // bonded is the total stake, delegations included
	ledger   *rewardLedger     // ledger is the separate computation, stopped at the same epoch
}

// TestScenarioRewards compares every reward paid by a 5-node cluster with a separate
// computation (rewardLedger). It crosses the cases where the amounts are easy to get
// wrong: stake withdrawn and delegated after an epoch closed but before it is paid, a
// delegator's share, and a validator that leaves, paid for its last epoch before its
// stake comes back.
func TestScenarioRewards(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, rewardsScenarioSize, harness.WithEpochLength(rewardsEpochLength))
	node0, cli := c.Node(0), c.Client(0)
	mover := walletFromNodeKey(t, c.Node(1))

	// Every coin the steps spend is funded first: a later one would move the founder's
	// reward coin, which is also the reserve.
	payer, payerCoin := fundedWallet(stepCtx(t), t, cli, node0, 10_000_000)
	moverCoin, hash, err := cli.Faucet(mover.Pubkey(), 1_000_000)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	waitNextBoundary(t, node0)
	before := readRewards(t, c)
	target, leaver := pickCounted(t, c, before.ledger)

	spendFees(t, c, cli, payer, payerCoin)
	waitNextBoundary(t, node0)

	// The epoch that just closed is paid at the next boundary, on the stakes it opened
	// with: what moves here must not change it.
	position := moveStake(t, c, cli, mover, moverCoin, target.Pubkey())
	spendFees(t, c, cli, payer, payerCoin)
	waitNextBoundary(t, node0)

	// The leaver asks to go first, so that the fees that follow are its last reward.
	requireNoErr(t, leaver.DeregisterValidator(cli))
	_, err = node0.WaitEvent(stepCtx(t), "epoch.validator.deregistered", harness.Attr("validator", hexID(leaver.Pubkey())))
	requireNoErr(t, err)
	spendFees(t, c, cli, payer, payerCoin)

	waitNextBoundary(t, node0)
	waitNextBoundary(t, node0)
	after := readRewards(t, c)

	t.Cleanup(func() {
		if t.Failed() {
			after.ledger.dump()
		}
	})

	requireRewardsMatch(t, before, after)
	requireStakesMatch(t, cli, after, position, mover.Pubkey(), target.Pubkey())
	requireRewardCasesCrossed(t, after.ledger, hexID(leaver.Pubkey()))
}

// pickCounted returns two validators whose vertices the chain was still committing when
// the last epoch closed: one to delegate to, one to leave. A validator can run and no
// longer be counted, after falling behind. It then earns nothing, and the cases this
// scenario exists for would not be crossed.
func pickCounted(t *testing.T, c *harness.Cluster, ledger *rewardLedger) (target, leaver *client.Wallet) {
	t.Helper()

	var counted []*client.Wallet
	for i := 2; i < rewardsScenarioSize; i++ {
		if w := walletFromNodeKey(t, c.Node(i)); ledger.stillCounted(hexID(w.Pubkey())) {
			counted = append(counted, w)
		}
	}

	if len(counted) < 2 {
		ledger.dump()
		t.Fatalf("%d of the validators this scenario can use still have their vertices committed, it needs 2", len(counted))
	}

	return counted[0], counted[1]
}

// spendFees sends a few fee-paying transactions, one after the other.
func spendFees(t *testing.T, c *harness.Cluster, cli *client.Client, payer *client.Wallet, coin [32]byte) {
	t.Helper()

	for range rewardsSplits {
		requireNoErr(t, payer.RefreshCoin(cli, coin))
		_, hash, err := payer.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	}
}

// moveStake has mover withdraw most of its stake and delegate part of it to target. It
// returns the position's ID.
func moveStake(t *testing.T, c *harness.Cluster, cli *client.Client, mover *client.Wallet, coin, target [32]byte) [32]byte {
	t.Helper()

	requireNoErr(t, mover.RefreshCoin(cli, coin))
	hash, err := mover.Unbond(cli, coin, mover.GetCoin(coin).Version, movedStake)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	requireNoErr(t, mover.RefreshCoin(cli, coin))
	position, hash, err := mover.Delegate(cli, coin, mover.GetCoin(coin).Version, target, movedDelegation)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	return position
}

// readRewards reads every reward coin just after a boundary, and replays the journal up
// to that boundary.
func readRewards(t *testing.T, c *harness.Cluster) rewardReading {
	t.Helper()

	node0, cli := c.Node(0), c.Client(0)
	founder := walletFromNodeKey(t, node0).Pubkey()
	epoch := latestEpoch(node0)

	balances := make(map[string]uint64)
	for validator, coin := range rewardCoins(t, node0, founder) {
		obj, err := cli.GetObject(coin)
		requireNoErr(t, err)
		balances[validator] = coinBalance(obj)
	}

	fp, err := cli.Fingerprint()
	requireNoErr(t, err)
	if now := latestEpoch(node0); now != epoch {
		t.Fatalf("epoch %d opened while the balances of epoch %d were read", now, epoch)
	}

	ledger := replayRewards(t, node0, hexID(founder), fp.TotalSupply, rewardsEpochLength, rewardsScenarioSize, epoch)

	return rewardReading{balances: balances, bonded: fp.TotalBonded, ledger: ledger}
}

// rewardCoins returns the coin each validator is paid in: the reserve for the founder,
// and for the others the coin the setup had them designate, the first they bonded from.
func rewardCoins(t *testing.T, node0 *harness.Node, founder [32]byte) map[string][32]byte {
	t.Helper()

	coins := map[string][32]byte{hexID(founder): genesis.GenesisCoinID(founder)}
	for _, ev := range node0.Journal().Events("stake.bonded") {
		validator := attrString(ev, "validator")
		if _, known := coins[validator]; known {
			continue
		}

		id, err := hex.DecodeString(attrString(ev, "coin"))
		requireNoErr(t, err)
		coins[validator] = [32]byte(id)
	}

	if len(coins) != rewardsScenarioSize {
		t.Fatalf("%d reward coins found, want one per validator (%d)", len(coins), rewardsScenarioSize)
	}

	return coins
}

// requireRewardsMatch checks each reward coin gained, between two readings, exactly what
// the ledger paid it.
func requireRewardsMatch(t *testing.T, before, after rewardReading) {
	t.Helper()

	for validator, balance := range after.balances {
		got := balance - before.balances[validator]
		want := after.ledger.paid[validator] - before.ledger.paid[validator]
		if got != want {
			t.Errorf("validator %s: its reward coin gained %d, the separate computation says %d", validator[:8], got, want)
		}
	}
}

// requireStakesMatch checks what the ledger added to stakes is there: in the delegator's
// position, and in the total the node reports.
func requireStakesMatch(t *testing.T, cli *client.Client, after rewardReading, position, delegator, validator [32]byte) {
	t.Helper()

	want := after.ledger.live[hexID(validator)].positions[hexID(position)]
	if want <= movedDelegation {
		paid := after.ledger.epoch - 2
		t.Errorf("the delegator earned nothing on %d: its validator had %d rounds committed in epoch %d, the last one paid",
			movedDelegation, len(after.ledger.rounds[paid][hexID(validator)]), paid)
	}
	requireDelegationPosition(t, cli, position, delegator, validator, want)

	if want := after.ledger.bonded(); after.bonded != want {
		t.Errorf("the node holds %d of stake, the separate computation says %d", after.bonded, want)
	}
}

// requireRewardCasesCrossed checks the run went through the cases it exists for: an
// epoch paid after a stake moved, and a leaver paid for the last epoch it held a seat
// in, then gone.
func requireRewardCasesCrossed(t *testing.T, ledger *rewardLedger, leaver string) {
	t.Helper()

	moved, lastPay := false, uint64(0)
	for _, s := range ledger.settled {
		moved = moved || s.stakeMoved
		if ledger.committee[s.epoch][leaver] != nil && ledger.committee[s.epoch+1][leaver] == nil {
			lastPay = s.earned[leaver]
		}
	}

	if !moved {
		t.Error("no epoch was paid after a stake moved")
	}
	if lastPay == 0 {
		t.Error("the leaver was not paid for its last epoch")
	}
	if ledger.live[leaver] != nil {
		t.Error("the leaver is still a member")
	}
}
