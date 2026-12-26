package scenarios

import (
	"context"
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// joinTogetherFounders is the cluster TestScenarioJoinTogether starts from.
	joinTogetherFounders = 3

	// joinTogetherJoiners is how many validators join at once: several times the
	// founders, so that most of the first committee it forms comes from them.
	joinTogetherJoiners = 9

	// joinTogetherEpochLength leaves them all the time to join and register within the
	// first epoch.
	joinTogetherEpochLength = 200
)

// TestScenarioJoinTogether has many validators join at the same moment, as when a network
// opens. Each syncs and registers while the others do. Every node must count them all,
// freeze the same committee at the boundary, and commit the same transactions.
func TestScenarioJoinTogether(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, joinTogetherFounders, harness.WithEpochLength(joinTogetherEpochLength))
	node0 := c.Node(0)
	cli := c.Client(0)

	t.Run("all_register", func(t *testing.T) {
		joiners := make([]*harness.Node, 0, joinTogetherJoiners)
		for range joinTogetherJoiners {
			joiners = append(joiners, c.SpawnWithCheckpoint(""))
		}

		for _, n := range joiners {
			_, err := n.WaitEvent(stepCtx(t), "sync.completed")
			requireNoErr(t, err)
			requireRegistered(t, node0, n)
		}

		if crossed := node0.Journal().Events("epoch.transitioned"); len(crossed) != 0 {
			t.Fatalf("the first epoch ended before they had all registered: %v", crossed)
		}
		waitValidatorCount(t, cli, joinTogetherFounders+joinTogetherJoiners)
	})

	t.Run("one_committee_with_all_of_them", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
		defer cancel()

		requireNoErr(t, c.WaitAll(ctx, "epoch.validators.frozen", harness.Attr("epoch", 1)))
		requireSameCommittee(t, c, 1, joinTogetherFounders+joinTogetherJoiners)
	})

	t.Run("they_commit_alike", func(t *testing.T) {
		w, coin := fundedWallet(stepCtx(t), t, cli, node0, 100_000)
		_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	})

	requireZeroRollback(t, c)
}
