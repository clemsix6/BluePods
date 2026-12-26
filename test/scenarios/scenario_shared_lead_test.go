package scenarios

import (
	"context"
	"testing"
	"time"

	"BluePods/test/harness"
)

// TestScenarioSharedLead asserts that every validator of a fresh cluster leads rounds that all
// the others commit. A validator leads only once the others have committed a vertex of its
// own: one that joins too far behind to be named by them is a member that never counts, and
// the cluster runs on one leader without any other sign of it.
func TestScenarioSharedLead(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	// leadBudget leaves each validator dozens of rounds in which it could be drawn.
	const leadBudget = 45 * time.Second

	c := harness.NewCluster(t, 5)

	ctx, cancel := context.WithTimeout(context.Background(), leadBudget)
	defer cancel()

	for _, n := range c.Nodes() {
		leader := harness.Attr("producer", hexID(walletFromNodeKey(t, n).Pubkey()))
		if err := c.WaitAll(ctx, "consensus.anchor.committed", leader); err != nil {
			t.Errorf("no round led by node %d was committed: %v", n.Index, err)
		}
	}

	requireZeroRollback(t, c)
}
