package scenarios

import (
	"context"
	"testing"

	"BluePods/test/harness"
)

const (
	// lateJoinerEpochLength is how long the founder decides alone: nobody else sits in
	// the committee before the first boundary.
	lateJoinerEpochLength = 200

	// lateJoinerRound is the round the last validator joins at, long after the others
	// and before anyone but the founder has led.
	lateJoinerRound = 150

	// lateJoinerEarly is how many validators join as soon as the network runs.
	lateJoinerEarly = 3

	// lateJoinerShare is what each of them bonds: one part in this many of the
	// founder's stake.
	lateJoinerShare = 4
)

// TestScenarioLateJoiner has a validator join a network that one founder has led alone
// for most of an epoch, while others signed beside it. Once those lead in their turn,
// every node must apply the same vertices for the same round, the last one to join
// included.
func TestScenarioLateJoiner(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, 1, harness.WithEpochLength(lateJoinerEpochLength))
	node0 := c.Node(0)
	stake := founderStake(t, c.Client(0), 1)

	early := make([]*harness.Node, 0, lateJoinerEarly)
	for range lateJoinerEarly {
		early = append(early, c.Spawn())
	}
	for _, n := range early {
		enterWithStake(t, c, n, stake/lateJoinerShare)
	}

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()
	requireNoErr(t, c.WaitAll(ctx, "consensus.anchor.committed", harness.AttrGE("round", lateJoinerRound)))

	requireRegistered(t, node0, c.Spawn())
	if crossed := node0.Journal().Events("epoch.transitioned"); len(crossed) != 0 {
		t.Fatalf("the first epoch ended before the last validator joined: nothing was tried: %v", crossed)
	}

	for _, n := range early {
		waitAnchorFrom(t, node0, n)
	}

	c.CheckInvariants(t)
}
