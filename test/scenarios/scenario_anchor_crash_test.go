package scenarios

import (
	"context"
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// anchorCrashScenarioSize is the validator count for TestScenarioAnchorCrash.
	anchorCrashScenarioSize = 5

	// anchorCrashSearchTimeout bounds the search for a round designated to another
	// producer than node 0. consensus.round.advanced fires for every newly
	// advanced round (checkCommits, on a short tick) and the per-round
	// designation is a deterministic hash spread roughly evenly across the
	// equally staked validators, so such a round turns up within a
	// handful of rounds.
	anchorCrashSearchTimeout = 60 * time.Second
)

// TestScenarioAnchorCrash reads a fresh consensus.round.advanced event's
// designated anchor producer and kills that node before its round is
// expected to decide. This is best effort: vertex production leads the
// commit cursor by design, but nothing GUARANTEES the kill wins a race
// against a very fast decision. If the designated node is node 0, which the
// scenario observes and submits through, the search keeps going for a later
// round designating another one. Either way
// the network must keep deciding: the target round is either explicitly
// skipped or covered by a later anchor's causal batch, and new traffic
// keeps committing. The killed node is restarted and must resume from the
// committed state it owns.
//
// Zero rollback is proven in-scenario (requireZeroRollback), independent of
// teardown's automatic convergence check.
func TestScenarioAnchorCrash(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, anchorCrashScenarioSize)
	node0 := c.Node(0)
	cli := c.Client(0)

	byPubkey := indexByPubkey(t, c)

	targetRound, victim := waitOtherDesignation(t, node0, byPubkey)
	t.Logf("anchor crash: round %d designated node %d", targetRound, victim)

	c.Kill(victim)
	if c.Node(victim).Alive() {
		t.Fatalf("node %d still alive after Kill", victim)
	}

	requireRoundHandled(t, c, targetRound)

	// New traffic still commits on the surviving 4.
	w, coin := fundedWallet(stepCtx(t), t, cli, node0, 200_000)
	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	newSegment := inSegmentAfter(c.Node(victim))

	c.Restart(victim)

	if resumed := c.Node(victim).Journal().Events("node.resumed", newSegment); len(resumed) != 1 {
		c.Dump(t)
		t.Fatalf("restarted anchor-crash victim %d recorded %d node.resumed events, want 1", victim, len(resumed))
	}

	requireZeroRollback(t, c)
}

// hexPubkey returns node n's Ed25519 public key as the lowercase hex string
// events carry.
func hexPubkey(t *testing.T, n *harness.Node) string {
	t.Helper()

	return hexID(walletFromNodeKey(t, n).Pubkey())
}

// indexByPubkey maps every cluster node's hex pubkey to its index.
func indexByPubkey(t *testing.T, c *harness.Cluster) map[string]int {
	t.Helper()

	out := make(map[string]int)
	for _, n := range c.Nodes() {
		out[hexPubkey(t, n)] = n.Index
	}

	return out
}

// waitOtherDesignation scans node0's consensus.round.advanced events in round
// order, starting from round 1, until one designates another node,
// returning that round and the designated node's index.
func waitOtherDesignation(t *testing.T, node0 *harness.Node, byPubkey map[string]int) (uint64, int) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), anchorCrashSearchTimeout)
	defer cancel()

	var nextMin uint64 = 1
	for {
		ev, err := node0.WaitEvent(ctx, "consensus.round.advanced", harness.AttrGE("round", nextMin))
		if err != nil {
			t.Fatalf("no round.advanced designating another producer than node 0 within %v: %v", anchorCrashSearchTimeout, err)
		}

		round, _ := ev.Attrs["round"].(float64)
		designated, _ := ev.Attrs["designated"].(string)
		nextMin = uint64(round) + 1

		idx, ok := byPubkey[designated]
		if !ok {
			t.Fatalf("round.advanced designated an unrecognized pubkey %s", designated)
		}

		if idx == node0.Index {
			continue
		}

		return uint64(round), idx
	}
}

// requireRoundHandled waits for the network to move past round: either an
// explicit consensus.round.skipped for it, or a consensus.anchor.committed
// at or past it. A later anchor's causal batch can cover an undecided
// round's vertices without ever emitting an anchor specifically FOR that
// round, so either shape is forward progress and neither is preferred.
func requireRoundHandled(t *testing.T, c *harness.Cluster, round uint64) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), stepTimeout)
	defer cancel()

	skipped := make(chan struct{})
	committed := make(chan struct{})

	go func() {
		if _, err := c.Node(0).WaitEvent(ctx, "consensus.round.skipped", harness.Attr("round", round)); err == nil {
			close(skipped)
		}
	}()
	go func() {
		if _, err := c.Node(0).WaitEvent(ctx, "consensus.anchor.committed", harness.AttrGE("round", round)); err == nil {
			close(committed)
		}
	}()

	select {
	case <-skipped:
		t.Logf("round %d handled: explicit consensus.round.skipped", round)
	case <-committed:
		t.Logf("round %d handled: covered by an anchor at or past it", round)
	case <-ctx.Done():
		c.Dump(t)
		t.Fatalf("round %d was neither skipped nor covered by a later anchor within %v", round, stepTimeout)
	}
}
