package scenarios

import (
	"context"
	"testing"
	"time"

	"BluePods/test/harness"
)

// TestProbeTeardownOnly commits one transfer once the fault is armed, lets rounds
// pass, and leaves the verdict to teardown alone.
func TestProbeTeardownOnly(t *testing.T) {
	c := harness.NewCluster(t, 5)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	at := func(round uint64) {
		_, err := c.Node(0).WaitEvent(ctx, "consensus.round.advanced", harness.AttrGE("round", round))
		requireNoErr(t, err)
	}

	at(150)
	fundedWallet(ctx, t, c.Client(0), c.Node(0), 1_000_000)
	at(210)
}
