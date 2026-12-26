package scenarios

import (
	"context"
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// fullDiskScenarioSize is the validator count for TestScenarioFullDisk: the
	// others keep a quorum without the one whose disk fails.
	fullDiskScenarioSize = 5

	// fullDiskVictim is the validator whose disk fails.
	fullDiskVictim = 3

	// fullDiskLimit is the size no file of the victim may pass. A restarted node
	// writes to a log of its own that starts empty, so it runs normally first and
	// fails in the middle of its work, well before the log would be rotated.
	fullDiskLimit = 256 << 10
)

// TestScenarioFullDisk has the kernel refuse a running validator's writes, as a full
// disk does. The validator must stop and say why, never carry on with a memory its
// disk does not match. The others go on without it, and once it has room again it
// resumes from what it had written and catches up.
//
// Teardown then proves the interrupted write left nothing behind: the validator holds
// the same state as the others, and never went back on a round.
func TestScenarioFullDisk(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, fullDiskScenarioSize)
	node0, victim := c.Node(0), c.Node(fullDiskVictim)
	cli := c.Client(0)

	w, coin := fundedWallet(stepCtx(t), t, cli, node0, 5_000_000)

	trafficCtx, stopTraffic := context.WithCancel(context.Background())
	defer stopTraffic()
	progress, results := startTraffic(trafficCtx, cli, node0, w, coin)
	waitProgress(stepCtx(t), t, progress, 2)

	t.Run("it_stops_and_says_why", func(t *testing.T) {
		testStopsOnFullDisk(t, c, victim)
	})

	t.Run("the_others_go_on", func(t *testing.T) {
		waitProgress(stepCtx(t), t, progress, progress.Load()+2)
		requireSplitEverywhere(t, c, cli)
	})

	t.Run("it_resumes_with_room_again", func(t *testing.T) {
		victim.LimitFiles(0)
		c.Restart(fullDiskVictim)
		requireSplitEverywhere(t, c, cli)
	})

	stopTraffic()
	requireNoErr(t, (<-results).err)
	requireZeroRollback(t, c)
}

// testStopsOnFullDisk restarts the victim with a cap on its files and waits for it to
// reach it. The first restart, without the cap, moves what the node already wrote out
// of its log, so that only what it writes from there on counts.
func testStopsOnFullDisk(t *testing.T, c *harness.Cluster, victim *harness.Node) {
	t.Helper()

	c.Kill(victim.Index)
	c.Restart(victim.Index)
	c.Kill(victim.Index)

	capped := inSegmentAfter(victim)
	victim.LimitFiles(fullDiskLimit)
	c.Restart(victim.Index)

	if _, err := victim.WaitEvent(stepCtx(t), "node.stopping", capped, harness.Attr("reason", "storage_failed")); err != nil {
		c.Dump(t)
		t.Fatalf("node %d did not stop on a full disk: %v", victim.Index, err)
	}

	code, err := victim.WaitExit(stepCtx(t))
	requireNoErr(t, err)
	if code != 1 {
		t.Fatalf("node %d exited with code %d on a full disk, want 1", victim.Index, code)
	}
}

// requireSplitEverywhere commits a payment and waits for it on every running node.
func requireSplitEverywhere(t *testing.T, c *harness.Cluster, cli *client.Client) {
	t.Helper()

	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 100_000)
	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
}
