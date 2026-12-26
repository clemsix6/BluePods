package scenarios

import (
	"context"
	"encoding/hex"
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// joinerStakeFounders is the cluster TestScenarioJoinerStake starts from. The
	// three sizes go together. Once joinerStakeDead founders are dead, the others are
	// short of a quorum of the founders alone, which is what a network that forgot the
	// joiners' stake would count. They stay short if a single joiner votes, while
	// everyone alive carries one.
	joinerStakeFounders = 4

	// joinerStakeDead is how many founders are killed once the joiners are in.
	joinerStakeDead = 2

	// joinerStakeJoiners is how many validators join and bond as much as a founder. They
	// are fewer than the founders, whose stake is all the faucet's reserve could match.
	joinerStakeJoiners = 2

	// joinerStakeEpochLength makes boundaries land often enough that the scenario
	// waits out one within its budget.
	joinerStakeEpochLength = 50

	// joinerStakeFeeMargin is what a joiner's coin holds beyond its stake, to pay
	// for the bond itself.
	joinerStakeFeeMargin = 10_000
)

// TestScenarioJoinerStake proves that a validator which joined a running cluster
// carries the weight it bonded. Two newcomers join a cluster still in its first
// epoch and bond as much as each founder. Once a boundary has admitted them, each
// gets an anchor committed, and the cluster survives losing half of its founders: it
// only can if the newcomers' stake is counted and both of them vote.
func TestScenarioJoinerStake(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, joinerStakeFounders, harness.WithEpochLength(joinerStakeEpochLength))
	cli := c.Client(0)
	stake := founderStake(t, cli, joinerStakeFounders)

	joiners := make([]*harness.Node, 0, joinerStakeJoiners)

	t.Run("joiners_bond_as_much_as_a_founder", func(t *testing.T) {
		for range joinerStakeJoiners {
			joiners = append(joiners, c.Spawn())
		}

		for _, n := range joiners {
			enterWithStake(t, c, n, stake)
		}
	})

	t.Run("a_boundary_admits_them", func(t *testing.T) {
		waitChurnBoundary(t, c.Node(0))
		waitEpochHolders(t, cli, joinerStakeFounders+joinerStakeJoiners)
	})

	t.Run("their_anchors_are_committed", func(t *testing.T) {
		for _, n := range joiners {
			waitAnchorFrom(t, c.Node(0), n)
		}
	})

	t.Run("their_votes_replace_the_dead_founders", func(t *testing.T) {
		for i := range joinerStakeDead {
			c.Kill(joinerStakeFounders - 1 - i)
		}

		w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 1_000_000)
		_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
		requireNoErr(t, err)

		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	})
}

// founderStake reads what each of the cluster's founders has at stake, which is the same
// for all of them, before anyone else bonds.
func founderStake(t *testing.T, cli *client.Client, founders uint64) uint64 {
	t.Helper()

	fp, err := cli.Fingerprint()
	requireNoErr(t, err)

	if fp.TotalBonded == 0 || fp.TotalBonded%founders != 0 {
		t.Fatalf("founders do not hold equal stakes: %d bonded in total", fp.TotalBonded)
	}

	return fp.TotalBonded / founders
}

// enterWithStake makes n, which registered itself when it joined, a validator with
// stake behind it: it funds n's own key from the founder, names that coin as n's
// reward coin, and bonds. The bond is awaited on its own event, which every node emits
// once the stake is there.
func enterWithStake(t *testing.T, c *harness.Cluster, n *harness.Node, stake uint64) {
	t.Helper()

	ctx := stepCtx(t)
	cli := c.Client(n.Index)
	w := walletFromNodeKey(t, n)

	requireRegistered(t, c.Node(0), n)

	coin, hash, err := c.Client(0).Faucet(w.Pubkey(), stake+joinerStakeFeeMargin)
	requireNoErr(t, err)
	requireVerdictAll(ctx, t, c, hash, true, "")

	requireNoErr(t, w.RegisterValidator(cli, n.QUICAddr, coin))
	requireNoErr(t, w.RefreshCoin(cli, coin))

	_, err = w.Bond(cli, coin, w.GetCoin(coin).Version, stake)
	requireNoErr(t, err)

	key := w.Pubkey()
	requireNoErr(t, c.WaitAll(ctx, "stake.bonded",
		harness.Attr("validator", hex.EncodeToString(key[:])), harness.Attr("amount", stake)))
}

// waitAnchorFrom blocks until observer commits an anchor that producer signed.
func waitAnchorFrom(t *testing.T, observer, producer *harness.Node) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), churnBoundaryTimeout)
	defer cancel()

	key := walletFromNodeKey(t, producer).Pubkey()
	if _, err := observer.WaitEvent(ctx, "consensus.anchor.committed", harness.Attr("producer", hex.EncodeToString(key[:]))); err != nil {
		t.Fatalf("node %d never got an anchor committed: %v", producer.Index, err)
	}
}
