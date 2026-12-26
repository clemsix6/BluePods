package scenarios

import (
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

// TestScenarioStrictStartKill kills one node of five as soon as the cluster is ready,
// which is a few rounds after the strict regime started, and requires the others to go
// on committing.
func TestScenarioStrictStartKill(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const victim = 4

	c := harness.NewCluster(t, 5)
	dumpDAGOnFailure(t, c)
	cli := c.Client(0)
	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 5_000_000)

	split := func() {
		_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
		requireNoErr(t, w.RefreshCoin(cli, coin))
	}

	split()
	c.Kill(victim)
	split()
}
