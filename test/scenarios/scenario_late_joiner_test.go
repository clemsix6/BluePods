package scenarios

import (
	"context"
	"testing"
	"time"

	"BluePods/test/harness"
)

const (
	// lateJoinerEpochLength is how long the founder decides alone: nobody else sits in
	// the committee before the first boundary.
	lateJoinerEpochLength = 400

	// lateJoinerRound is the round the last validator joins at, before anyone but the
	// founder has led. It is further from the others' arrival than the history a snapshot
	// carries, so the oldest vertices they signed are not in the one it starts from.
	lateJoinerRound = 300

	// lateJoinerTimeout bounds the wait for that round.
	lateJoinerTimeout = 6 * time.Minute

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

	ctx, cancel := context.WithTimeout(context.Background(), lateJoinerTimeout)
	defer cancel()
	requireNoErr(t, c.WaitAll(ctx, "consensus.anchor.committed", harness.AttrGE("round", lateJoinerRound)))

	requireRegistered(t, node0, c.Spawn())
	if crossed := node0.Journal().Events("epoch.transitioned"); len(crossed) != 0 {
		t.Fatalf("the first epoch ended before the last validator joined: nothing was tried: %v", crossed)
	}

	for _, n := range early {
		waitAnchorFrom(t, node0, n)
	}

	requireOldVerticesAtOnce(t, node0)
	c.CheckInvariants(t)
}

// requireOldVerticesAtOnce requires n to have committed, in one round, more vertices than
// the rounds the founder led alone. The founder does not wait for the others while it is
// a quorum by itself, so their vertices pile up until it cites them all at once. Without
// such a round, the last validator to join had nothing to apply differently.
func requireOldVerticesAtOnce(t *testing.T, n *harness.Node) {
	t.Helper()

	var most float64
	for _, ev := range n.Journal().Events("consensus.anchor.committed", harness.AttrGE("round", lateJoinerRound)) {
		vertices, _ := ev.Attrs["vertices"].(float64)
		most = max(most, vertices)
	}

	t.Logf("the largest round applied %.0f vertices", most)
	if most < lateJoinerRound {
		t.Fatalf("no round applied more than %.0f vertices: nothing had piled up, so nothing was tried", most)
	}
}
