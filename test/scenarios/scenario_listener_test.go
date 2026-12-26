package scenarios

import (
	"bytes"
	"context"
	"encoding/hex"
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// listenerBaseSize is the validator count of the network being listened to.
	listenerBaseSize = 5

	// listenerEpochLength is short enough for the listener to live through an
	// epoch change within the scenario.
	listenerEpochLength = 60

	// listenerReplication shards an object across fewer nodes than there are
	// validators.
	listenerReplication = 3
)

// TestScenarioListener follows a network with a node in listener mode: it joins
// through the same verified path as a validator, commits everything the network
// commits, answers reads, passes on what clients submit to it, and comes back
// from a crash on its own state. It never registers and never produces a vertex.
//
// Teardown compares it to the validators: same round, same state fingerprint,
// rewards of the epochs it lived through included.
func TestScenarioListener(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, listenerBaseSize, harness.WithEpochLength(listenerEpochLength))
	node0 := c.Node(0)
	cli := c.Client(0)

	w, coin := fundedWallet(stepCtx(t), t, cli, node0, 5_000_000)

	listener := c.SpawnListener()
	listenerCli := c.Client(listener.Index)

	t.Run("follows", func(t *testing.T) {
		requireSplitEverywhere(t, c, cli, w, coin)
		requireIndexAnchorMatches(t, c, node0, listener)
	})

	t.Run("passes_on_submissions", func(t *testing.T) {
		requireSplitEverywhere(t, c, listenerCli, w, coin)
	})

	t.Run("answers_reads", func(t *testing.T) {
		testListenerReads(t, c, cli, listenerCli, w, coin)
	})

	t.Run("lives_through_an_epoch_change", func(t *testing.T) {
		testListenerEpochChange(t, node0, listener)
	})

	t.Run("resumes_after_a_crash", func(t *testing.T) {
		testListenerRestart(t, c, cli, listener, w, coin)
	})

	t.Run("takes_no_part", func(t *testing.T) {
		requireNoPart(t, cli, node0, listener)
	})
}

// requireSplitEverywhere commits a transfer through cli and requires every alive
// node to accept it. The wallet's coin is current again when it returns.
func requireSplitEverywhere(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	requireNoErr(t, w.RefreshCoin(cli, coin))
}

// testListenerReads reads through the listener an object every node holds, then
// one only its holders do: the listener is never a holder, so it has to fetch
// that one from them.
func testListenerReads(t *testing.T, c *harness.Cluster, cli, listenerCli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	sharded, hash, err := w.CreateObject(cli, listenerReplication, []byte("sharded"), coin)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	waitHolders(stepCtx(t), t, c, sharded, listenerReplication)

	for name, id := range map[string][32]byte{"coin": coin, "sharded object": sharded} {
		want, err := cli.GetObject(id)
		requireNoErr(t, err)
		got, err := listenerCli.GetObject(id)
		requireNoErr(t, err)

		if got.Version != want.Version || !bytes.Equal(got.Content, want.Content) {
			t.Errorf("%s read through the listener: version %d, content %x; a validator answers version %d, content %x",
				name, got.Version, got.Content, want.Version, want.Content)
		}
	}

	if local, err := listenerCli.GetObjectLocal(sharded); err == nil && local != nil {
		t.Errorf("the listener stores an object it is not a holder of")
	}

	requireTxStatusMatchesCommit(t, listenerCli, hash, true)
}

// testListenerEpochChange waits for the next epoch change and requires the
// listener to freeze the same validator set as the founder for that epoch.
func testListenerEpochChange(t *testing.T, node0, listener *harness.Node) {
	t.Helper()

	waitNextBoundary(t, node0)
	epoch := latestEpoch(node0)

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()

	want, err := node0.WaitEvent(ctx, "epoch.validators.frozen", harness.Attr("epoch", epoch))
	requireNoErr(t, err)
	got, err := listener.WaitEvent(ctx, "epoch.validators.frozen", harness.Attr("epoch", epoch))
	requireNoErr(t, err)

	if got.Attrs["root"] != want.Attrs["root"] {
		t.Fatalf("epoch %d: the listener froze validator set %v, the founder %v", epoch, got.Attrs["root"], want.Attrs["root"])
	}
}

// testListenerRestart kills the listener, commits without it, and requires it to
// come back on its own state and to catch up.
func testListenerRestart(t *testing.T, c *harness.Cluster, cli *client.Client, listener *harness.Node, w *client.Wallet, coin [32]byte) {
	t.Helper()

	c.Kill(listener.Index)
	requireSplitEverywhere(t, c, cli, w, coin)

	newSegment := inSegmentAfter(listener)
	c.Restart(listener.Index)

	if resumed := listener.Journal().Events("node.resumed", newSegment); len(resumed) != 1 {
		t.Fatalf("the restarted listener recorded %d node.resumed events, want 1", len(resumed))
	}

	requireSplitEverywhere(t, c, cli, w, coin)
}

// requireNoPart requires that the listener, across all its runs, produced no
// vertex and never entered the validator set.
func requireNoPart(t *testing.T, cli *client.Client, node0, listener *harness.Node) {
	t.Helper()

	if produced := listener.Journal().Events("consensus.vertex.produced"); len(produced) != 0 {
		t.Errorf("the listener produced %d vertices", len(produced))
	}

	wallet := walletFromNodeKey(t, listener)
	key := wallet.Pubkey()
	if registered := node0.Journal().Events("epoch.validator.registered", harness.Attr("validator", hex.EncodeToString(key[:]))); len(registered) != 0 {
		t.Error("the listener registered as a validator")
	}

	status, err := cli.Status()
	requireNoErr(t, err)
	if status.Validators != listenerBaseSize {
		t.Errorf("the network counts %d validators, want %d", status.Validators, listenerBaseSize)
	}
}
