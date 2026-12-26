package scenarios

import (
	"context"
	"encoding/hex"
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// churnBaseSize is the initial cluster size: founders, who hold their seats from
	// the first epoch and take none of the cap.
	churnBaseSize = 2

	// churnEpochLength makes boundaries land roughly every 20-30s (matching
	// the epochsLength precedent in scenario_epochs_test.go) so the scenario
	// crosses several within its budget.
	churnEpochLength = 50

	// churnMaxChurn is the cluster's max validator additions admitted per
	// epoch boundary (harness.WithMaxChurn), the option under test.
	churnMaxChurn = 1

	// churnSpawnCount is how many nodes are spawned onto the base cluster,
	// one at a time, each expected to cross its own boundary before the next
	// spawns, so growth is spread over churnSpawnCount separate boundaries.
	churnSpawnCount = 3

	// churnBoundaryTimeout bounds one wait for the next epoch boundary.
	churnBoundaryTimeout = 3 * time.Minute
)

// TestScenarioChurn drives harness.WithMaxChurn, whitepaper §10's churn
// limiting at epoch boundaries: a cluster admits at most maxChurn new
// validators into the frozen epoch-holder set per boundary, deferring the
// rest rather than admitting every pending registration at once.
//
// The base cluster is made of founders, whom no boundary admits: the scenario's own
// spawns are the only thing churn limiting is observed acting on.
func TestScenarioChurn(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, churnBaseSize,
		harness.WithMaxChurn(churnMaxChurn),
		harness.WithEpochLength(churnEpochLength),
	)
	node0 := c.Node(0)
	cli := c.Client(0)

	spawned := make([]*harness.Node, 0, churnSpawnCount)

	t.Run("additions_capped_per_boundary", func(t *testing.T) {
		for i := 0; i < churnSpawnCount; i++ {
			n := c.Spawn()
			spawned = append(spawned, n)

			requireSoleAddition(t, node0, n)
		}

		requireEveryBoundaryCapped(t, node0)
	})

	t.Run("all_eventually_join", func(t *testing.T) {
		waitEpochHolders(t, cli, churnBaseSize+churnSpawnCount)
		requireSpreadAcrossBoundaries(t, node0)

		for _, n := range spawned {
			requireRegistered(t, node0, n)
		}
	})
}

// requireSoleAddition waits for the next boundary after spawning n and
// asserts its "added" attribute is exactly n's pubkey: one addition, admitted
// whole, never deferred or batched with another.
func requireSoleAddition(t *testing.T, node0 *harness.Node, n *harness.Node) {
	t.Helper()

	ev := waitChurnBoundary(t, node0)
	added := attrStrings(ev.Attrs["added"])

	w := walletFromNodeKey(t, n)
	pubkey := w.Pubkey()
	pk := hex.EncodeToString(pubkey[:])

	if len(added) != 1 || added[0] != pk {
		t.Fatalf("boundary after spawning node %d: added = %v, want [%s]", n.Index, added, pk)
	}
}

// requireEveryBoundaryCapped asserts every epoch.transitioned event node0 has
// recorded so far carries an "added" list no longer than churnMaxChurn, the
// cap itself, independent of which addition it names.
func requireEveryBoundaryCapped(t *testing.T, node0 *harness.Node) {
	t.Helper()

	for _, ev := range node0.Journal().Events("epoch.transitioned") {
		if got := len(attrStrings(ev.Attrs["added"])); got > churnMaxChurn {
			t.Fatalf("epoch %v: added %d validators, exceeds maxChurn %d: %v",
				ev.Attrs["epoch"], got, churnMaxChurn, ev.Attrs["added"])
		}
	}
}

// requireSpreadAcrossBoundaries asserts node0 needed at least one boundary
// per spawned node to fully admit the churned additions, confirming growth was
// actually spread out rather than (incorrectly) admitted all at once.
func requireSpreadAcrossBoundaries(t *testing.T, node0 *harness.Node) {
	t.Helper()

	boundaries := len(node0.Journal().Events("epoch.transitioned"))
	if boundaries < churnSpawnCount {
		t.Fatalf("only %d epoch boundaries elapsed, want at least %d (one per spawn): "+
			"churn cap did not spread admissions", boundaries, churnSpawnCount)
	}
}

// waitChurnBoundary blocks until node0 records one more epoch.transitioned
// than it has now, bounded by churnBoundaryTimeout, and returns that new
// event.
func waitChurnBoundary(t *testing.T, node0 *harness.Node) harness.Event {
	t.Helper()

	seen := len(node0.Journal().Events("epoch.transitioned"))

	ctx, cancel := context.WithTimeout(context.Background(), churnBoundaryTimeout)
	defer cancel()

	waitEventCount(ctx, t, node0, "epoch.transitioned", seen+1)

	events := node0.Journal().Events("epoch.transitioned")
	return events[len(events)-1]
}

// waitEpochHolders polls cli's Status until EpochHolders (the churn-gated
// frozen-snapshot count, distinct from the unfiltered live Validators count)
// reaches want, bounded by churnBoundaryTimeout. By the time all_eventually_join
// runs, requireSoleAddition has already waited out every boundary the growth
// needed, so this returns almost immediately; the bound is a safety margin,
// not an expected wait.
func waitEpochHolders(t *testing.T, cli *client.Client, want int) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), churnBoundaryTimeout)
	defer cancel()

	ticker := time.NewTicker(networkPollInterval)
	defer ticker.Stop()

	for {
		status, err := cli.Status()
		if err == nil && int(status.EpochHolders) == want {
			return
		}

		select {
		case <-ticker.C:
			continue
		case <-ctx.Done():
			got := -1
			if err == nil {
				got = int(status.EpochHolders)
			}
			t.Fatalf("epoch-holder count never reached %d (last: %d)", want, got)
			return
		}
	}
}
