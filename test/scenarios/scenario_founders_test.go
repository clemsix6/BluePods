package scenarios

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// foundersStarted is how many founders start together. With one more in the file,
	// they are the fewest that hold a quorum without it.
	foundersStarted = 3

	// foundersLate is the founder of the file that starts long after the others.
	foundersLate = foundersStarted

	// foundersLost is the founder that loses its disk.
	foundersLost = 1

	// foundersHeadStart is the round the others commit before the late founder starts:
	// past the history a snapshot carries, so what it misses is more than any joiner is
	// ever given.
	foundersHeadStart = 120

	// foundersHeadStartTimeout bounds the wait for that round.
	foundersHeadStartTimeout = 5 * time.Minute

	// foundersJoinEpochLength leaves a validator time to join and register within the
	// first epoch.
	foundersJoinEpochLength = 200
)

// TestScenarioFounders drives what is particular to the nodes a network file names. One
// that starts long after the others catches up from round 0 without taking state from
// anyone. One that lost its disk is refused a second start from the file, which would have
// it sign its first rounds twice, and comes back through a sync. And the committee of the
// first epoch is theirs on every node, whoever joins meanwhile.
func TestScenarioFounders(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	t.Run("late_or_without_their_disk", testFoundersStarts)
	t.Run("same_committees_after_a_join", testFoundersCommittees)
}

// testFoundersStarts takes one cluster through the late start of a founder, then through
// the loss of another's disk.
func testFoundersStarts(t *testing.T) {
	c := harness.NewCluster(t, foundersStarted, harness.WithLateFounders(1))
	cli := c.Client(0)
	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 1_000_000)

	t.Run("a_late_founder_catches_up", func(t *testing.T) {
		testLateFounder(t, c, cli, w, coin)
	})

	t.Run("a_lost_disk_needs_an_upstream", func(t *testing.T) {
		testLostDisk(t, c, cli, w, coin)
	})

	requireZeroRollback(t, c)
}

// testLateFounder starts the last founder once the others are far ahead, and requires it
// to reach their state on its own.
func testLateFounder(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	requireSplitEverywhere(t, c, cli, w, coin)

	ctx, cancel := context.WithTimeout(context.Background(), foundersHeadStartTimeout)
	defer cancel()
	requireNoErr(t, c.WaitAll(ctx, "consensus.anchor.committed", harness.AttrGE("round", foundersHeadStart)))

	c.StartFounder(foundersLate)
	late := c.Node(foundersLate)

	_, err := late.WaitEvent(stepCtx(t), "consensus.anchor.committed", harness.AttrGE("round", latestAnchorRound(c.Node(0))))
	requireNoErr(t, err)

	for _, name := range []string{"sync.snapshot.applied", "sync.completed", "node.resumed"} {
		if got := late.Journal().Events(name); len(got) != 0 {
			t.Errorf("the late founder recorded %s: it must start from the network file", name)
		}
	}

	requireSplitEverywhere(t, c, cli, w, coin)
	c.CheckInvariants(t)
}

// testLostDisk starts a stopped founder again over an empty directory. The others hold
// what it signed, so it must refuse and say what to do, having signed nothing. Given an
// upstream it syncs, and the cluster never stops committing.
func testLostDisk(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	lost := c.Node(foundersLost)
	secondStart := inSegmentAfter(lost)

	requireNoErr(t, lost.Stop())
	c.LoseDisk(foundersLost)
	requireNoErr(t, lost.Restart())

	requireRefusedStart(t, lost, secondStart)
	requireSplitEverywhere(t, c, cli, w, coin)

	c.Resync(foundersLost)
	if synced := lost.Journal().Events("sync.completed", secondStart); len(synced) != 1 {
		t.Fatalf("the founder recorded %d sync.completed events once given an upstream, want 1", len(synced))
	}

	requireSplitEverywhere(t, c, cli, w, coin)
}

// requireRefusedStart requires the start of founder that segment selects to end in an
// exit that names the option to start again with, and not to have signed a vertex.
func requireRefusedStart(t *testing.T, founder *harness.Node, segment harness.Pred) {
	t.Helper()

	code, err := founder.WaitExit(stepCtx(t))
	requireNoErr(t, err)
	if code != 1 {
		t.Fatalf("the founder that lost its disk exited with code %d, want 1", code)
	}

	said, err := os.ReadFile(filepath.Join(founder.Dir, "stderr.log"))
	requireNoErr(t, err)
	if !strings.Contains(string(said), "--bootstrap-addr") {
		t.Errorf("the refusal does not name --bootstrap-addr:\n%s", said)
	}
	if signed := founder.Journal().Events("consensus.vertex.produced", segment); len(signed) != 0 {
		t.Errorf("the founder signed %d vertices before it refused to start", len(signed))
	}
}

// testFoundersCommittees has a validator join during the first epoch, and compares what
// every node froze: the founders alone for that epoch, and the same committee, the
// newcomer included, from the first boundary.
func testFoundersCommittees(t *testing.T) {
	c := harness.NewCluster(t, foundersStarted, harness.WithEpochLength(foundersJoinEpochLength))
	node0 := c.Node(0)

	requireRegistered(t, node0, c.Spawn())
	if crossed := node0.Journal().Events("epoch.transitioned"); len(crossed) != 0 {
		t.Fatalf("the first epoch ended before the newcomer had registered: %v", crossed)
	}

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()
	requireNoErr(t, c.WaitAll(ctx, "epoch.validators.frozen", harness.Attr("epoch", 1)))

	requireSameCommittee(t, c, 0, foundersStarted)
	requireSameCommittee(t, c, 1, foundersStarted+1)
}

// requireSameCommittee requires every node to have frozen one and the same committee for
// epoch, of size validators.
func requireSameCommittee(t *testing.T, c *harness.Cluster, epoch uint64, size int) {
	t.Helper()

	var want any
	for _, n := range c.Nodes() {
		frozen := n.Journal().Events("epoch.validators.frozen", harness.Attr("epoch", epoch))
		if len(frozen) == 0 {
			t.Fatalf("node %d froze no committee for epoch %d", n.Index, epoch)
		}

		for _, ev := range frozen {
			if want == nil {
				want = ev.Attrs["root"]
			}
			if got := ev.Attrs["validators"]; ev.Attrs["root"] != want || got != float64(size) {
				t.Errorf("node %d froze %v validators for epoch %d under root %v, want %d under %v",
					n.Index, got, epoch, ev.Attrs["root"], size, want)
			}
		}
	}
}
