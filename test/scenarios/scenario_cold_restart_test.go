package scenarios

import (
	"os"
	"path/filepath"
	"testing"

	"BluePods/internal/network"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// coldRestartEpochsSize is the validator count for
	// TestScenarioColdRestartEpochs.
	coldRestartEpochsSize = 5

	// coldRestartEpochsLength keeps epoch boundaries frequent enough that the
	// scenario crosses one before the restart and another after it within budget.
	coldRestartEpochsLength = 50
)

const (
	// coldRestartScenarioSize is the validator count for TestScenarioColdRestart.
	coldRestartScenarioSize = 5

	// coldRestartFunding funds the wallet driving Phase A's ordinary splits.
	coldRestartFunding = uint64(5_000_000)

	// coldRestartSplitAmount/Count size Phase A's "normal life" traffic.
	coldRestartSplitAmount = uint64(500_000)
	coldRestartSplitCount  = 3

	// coldRestartFounderBondAmount is bonded by the FOUNDER, on top of its
	// genesis self-stake, before extinction. Without this step the founder's
	// live self-stake never diverges from its genesis value in the first
	// place, and a restart re-seeding it back to that SAME value would be
	// indistinguishable from correct behavior: the bond gives the restart a
	// live divergence it must preserve, so founder_stake_preserved tests the
	// durable restore rather than a tautology.
	coldRestartFounderBondAmount = uint64(7_000_000)

	// coldRestartFounderFundAmount funds the founder's own extra bond coin:
	// the bonded amount plus headroom for the bond transaction's own gas fee
	// (mirrors test/harness/setup.go's bondFeeMargin).
	coldRestartFounderFundAmount = coldRestartFounderBondAmount + 10_000

	// coldRestartTrafficFunding/Amount size the post-restart liveness check's
	// split.
	coldRestartTrafficFunding = uint64(100_000)
	coldRestartTrafficAmount  = uint64(1_000)
)

// TestScenarioColdRestart is the one scenario in this corpus that stops the
// ENTIRE cluster, bootstrap node included, and brings it back from a cold
// start. No other scenario ever restarts the bootstrap: TestScenarioCrash
// explicitly kills a non-bootstrap victim instead, because bootstrap's
// restart takes a different code path (cmd/node's seedGenesisState /
// consensus.DAG.SeedGenesisValidator), and this scenario exercises that
// path: rebuilding the live validator set from durable state and re-seeding
// the founder merge-safely.
//
// Phase A gives the founder's self-stake a live divergence from its genesis
// value (an extra bond on top of the genesis self-stake) before stopping
// everything, so the restart has something to lose. Phase B stops every
// node gracefully (non-bootstrap first, bootstrap last), also exercising the
// node.stopping event path (graceful SIGTERM), which no other scenario
// triggers (every other adversarial scenario uses Kill). Phase C brings the
// bootstrap node back first, in bootstrap mode, over its own data directory,
// then brings the other four back one at a time, each resuming from the
// committed state it stopped on; the first of them is also started once over
// a directory in another format, which it must refuse. Phase D confirms the cardinal
// properties hold across the cold restart, with founder_stake_preserved as
// the discriminating sub-test for the durable validator-set restore.
//
// The restart rebuilds the live validator set from the snapshot persisted
// with the commit cursor (buildValidatorSet loads it), so every validator's
// stake comes back and totalBonded no longer collapses to the founder's bare
// genesis self-stake. Any residual per-node supply-identity gap at teardown
// is the small per-registration storage-deposit leak from this cluster's
// four non-founder registrations (a separate, still-open issue), a few
// thousand units — not the cluster-scale validator-set loss.
//
// founder_stake_preserved asserts the CORRECT behavior and holds: the
// founder's totalBonded and coinsTotal survive a bootstrap restart
// unchanged. The bootstrap start rebuilds the live validator set from
// durable state — buildValidatorSet (cmd/node/init.go) restores the set
// persisted with the commit cursor rather than starting from the bare local
// identity — and SeedGenesisValidator is merge-safe, so it never regresses
// the founder's live self-stake or reward coin back to genesis. The bond
// applied in Phase A therefore stays bonded, and the coin debited to fund it
// stays debited. See the sub-test for the exact before/after numbers logged
// as evidence.
func TestScenarioColdRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, coldRestartScenarioSize)
	node0 := c.Node(0)
	cli0 := c.Client(0)

	preRound, preFingerprints, w, coin := coldRestartPhaseA(t, c, node0, cli0)
	coldRestartPhaseB(t, c, node0)
	coldRestartPhaseC(t, c, node0)
	coldRestartPhaseD(t, c, node0, cli0, w, coin, preRound, preFingerprints)
}

// coldRestartPhaseA drives normal cluster life before extinction: a funded
// wallet performs a few ordinary splits (all committed everywhere), then the
// founder bonds extra self-stake on top of its genesis figure so the
// restart in Phase C has a live divergence to erase. It returns the
// committed round reached, every alive node's fingerprint, and the wallet
// and coin whose state Phase D confirms survives.
func coldRestartPhaseA(t *testing.T, c *harness.Cluster, node0 *harness.Node, cli0 *client.Client) (uint64, map[int]*network.FingerprintResponse, *client.Wallet, [32]byte) {
	t.Helper()

	w, coin := fundedWallet(stepCtx(t), t, cli0, node0, coldRestartFunding)

	for i := 0; i < coldRestartSplitCount; i++ {
		_, hash, err := w.Split(cli0, coin, coldRestartSplitAmount, client.NewWallet().Pubkey())
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
		requireNoErr(t, w.RefreshCoin(cli0, coin))
	}

	founder := walletFromNodeKey(t, node0)

	founderCoin, faucetHash, err := cli0.Faucet(founder.Pubkey(), coldRestartFounderFundAmount)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, faucetHash)
	requireNoErr(t, founder.RefreshCoin(cli0, founderCoin))

	bondHash, err := founder.Bond(cli0, founderCoin, founder.GetCoin(founderCoin).Version, coldRestartFounderBondAmount)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, bondHash, true, "")

	preFingerprints := make(map[int]*network.FingerprintResponse, len(c.Alive()))
	for _, n := range c.Alive() {
		fp, err := client.NewQUICTransport(n.QUICAddr).Fingerprint()
		requireNoErr(t, err)
		preFingerprints[n.Index] = fp
	}
	preRound := preFingerprints[node0.Index].Round

	t.Logf("pre-extinction: committed round=%d, node 0 totalBonded=%d coinsTotal=%d totalSupply=%d (founder bonded +%d on top of genesis self-stake)",
		preRound, preFingerprints[node0.Index].TotalBonded, preFingerprints[node0.Index].CoinsTotal,
		preFingerprints[node0.Index].TotalSupply, coldRestartFounderBondAmount)

	return preRound, preFingerprints, w, coin
}

// coldRestartPhaseB stops every node gracefully, non-bootstrap nodes first
// and the bootstrap node last, confirms none of them is alive afterward, and
// confirms Stop's graceful SIGTERM actually exercised the node.stopping
// event path (no other scenario in this corpus uses Stop; every other
// adversarial scenario kills instead).
func coldRestartPhaseB(t *testing.T, c *harness.Cluster, node0 *harness.Node) {
	t.Helper()

	for i := coldRestartScenarioSize - 1; i >= 1; i-- {
		requireNoErr(t, c.Node(i).Stop())
	}
	requireNoErr(t, node0.Stop())

	for _, n := range c.Nodes() {
		if n.Alive() {
			t.Fatalf("node %d still alive after Stop", n.Index)
		}
	}

	for _, n := range c.Nodes() {
		if evs := n.Journal().Events("node.stopping", harness.Attr("reason", "terminated")); len(evs) == 0 {
			t.Fatalf("node %d: graceful Stop recorded no node.stopping(reason=terminated) event", n.Index)
		}
	}
}

// coldRestartPhaseC brings the cluster back from total extinction: the
// bootstrap node first, in bootstrap mode over its own data directory
// (Node.Restart's syncFrom argument is irrelevant for the node that started
// as the cluster's bootstrap identity, since it always restarts with
// --bootstrap and no --bootstrap-addr — see test/harness/node.go), waited
// for via node.ready in the NEW journal segment (mirroring
// Cluster.Restart's own e.Seg >= nextSeg pattern, test/harness/cluster.go);
// then the other four through the ordinary Cluster.Restart.
//
// Every one of the four resumes from its own data directory (node.resumed):
// this is the recovery that CANNOT go through a join. The four come back one
// at a time, so the first of them sees a single live node holding a minority
// of the stake — no quorum exists to attest anything to it, and none can
// exist until enough of them are back. A restart that had to prove its state
// to the network before going live would deadlock the whole cluster here, by
// construction. Resuming is what makes extinction recoverable: each node
// already owns the history it stopped on.
func coldRestartPhaseC(t *testing.T, c *harness.Cluster, node0 *harness.Node) {
	t.Helper()

	bootstrapSegment := inSegmentAfter(node0)

	requireNoErr(t, node0.Restart(""))

	if _, err := node0.WaitEvent(stepCtx(t), "node.ready", bootstrapSegment); err != nil {
		c.Dump(t)
		t.Fatalf("bootstrap node did not become ready after cold restart: %v", err)
	}

	testRefusesAnotherFormat(t, c.Node(1), node0)

	for i := 1; i < coldRestartScenarioSize; i++ {
		n := c.Node(i)
		newSegment := inSegmentAfter(n)

		c.Restart(i)

		if resumed := n.Journal().Events("node.resumed", newSegment); len(resumed) != 1 {
			c.Dump(t)
			t.Fatalf("node %d recorded %d node.resumed events after the cold restart, want 1: it tried to re-adopt its own committed state from a peer, which no quorum is alive to attest", i, len(resumed))
		}
	}
}

// testRefusesAnotherFormat starts a stopped node over a data directory that carries the
// format of another version. The node must refuse it, say why, and exit with an error.
// The directory then gets its own format back: the restart that follows this one shows
// that the refusal touched nothing in it.
func testRefusesAnotherFormat(t *testing.T, stopped, source *harness.Node) {
	t.Helper()

	path := filepath.Join(stopped.Dir, "format")
	own, err := os.ReadFile(path)
	requireNoErr(t, err)
	requireNoErr(t, os.WriteFile(path, []byte("another version\n"), 0o644))

	refused := inSegmentAfter(stopped)
	requireNoErr(t, stopped.Restart(source.QUICAddr))

	code, err := stopped.WaitExit(stepCtx(t))
	requireNoErr(t, err)
	if code != 1 {
		t.Fatalf("node %d exited with code %d over a directory in another format, want 1", stopped.Index, code)
	}
	if stops := stopped.Journal().Events("node.stopping", refused, harness.Attr("reason", "data_format")); len(stops) != 1 {
		t.Fatalf("node %d recorded %d node.stopping(reason=data_format) events over a directory in another format, want 1", stopped.Index, len(stops))
	}

	requireNoErr(t, os.WriteFile(path, own, 0o644))
}

// coldRestartPhaseD runs Phase D's five sub-tests: zero rollback across the
// restart, the wallet's coin surviving unchanged, the committed round
// resuming past its pre-extinction value, the founder's stake/coin
// conservation (the discriminating sub-test for the durable validator-set
// restore), and ordinary traffic committing on all five nodes again.
func coldRestartPhaseD(t *testing.T, c *harness.Cluster, node0 *harness.Node, cli0 *client.Client, w *client.Wallet, coin [32]byte, preRound uint64, preFingerprints map[int]*network.FingerprintResponse) {
	t.Helper()

	t.Run("zero_rollback_across_restart", func(t *testing.T) {
		requireZeroRollback(t, c)
	})

	t.Run("state_survives", func(t *testing.T) {
		requireUnchangedOwner(t, cli0, coin, w.Pubkey())

		obj, err := cli0.GetObject(coin)
		requireNoErr(t, err)

		wantBalance := w.GetCoin(coin).Balance
		if got := coinBalance(obj); got != wantBalance {
			t.Fatalf("wallet coin balance across cold restart: got %d, want unchanged %d", got, wantBalance)
		}
	})

	t.Run("resumes_not_regresses", func(t *testing.T) {
		ctx := stepCtx(t)
		if err := c.WaitAll(ctx, "consensus.anchor.committed", harness.AttrGE("round", preRound+1)); err != nil {
			c.Dump(t)
			t.Fatalf("cluster did not resume past its pre-extinction committed round %d: %v", preRound, err)
		}
	})

	t.Run("founder_stake_preserved", func(t *testing.T) {
		postFp, err := client.NewQUICTransport(node0.QUICAddr).Fingerprint()
		requireNoErr(t, err)
		preFp := preFingerprints[node0.Index]

		t.Logf("node 0 fingerprint across cold restart: totalBonded pre=%d post=%d (delta %d), coinsTotal pre=%d post=%d (delta %d)",
			preFp.TotalBonded, postFp.TotalBonded, int64(postFp.TotalBonded)-int64(preFp.TotalBonded),
			preFp.CoinsTotal, postFp.CoinsTotal, int64(postFp.CoinsTotal)-int64(preFp.CoinsTotal))

		if postFp.TotalBonded != preFp.TotalBonded {
			t.Fatalf("node 0 totalBonded not conserved across a bootstrap restart: pre=%d post=%d "+
				"(the restart must rebuild the live validator set from durable state and re-seed the founder merge-safely, "+
				"preserving the %d bonded on top of its genesis self-stake before extinction)",
				preFp.TotalBonded, postFp.TotalBonded, coldRestartFounderBondAmount)
		}
		if postFp.CoinsTotal != preFp.CoinsTotal {
			t.Fatalf("node 0 coinsTotal not conserved across a bootstrap restart: pre=%d post=%d "+
				"(the coin debited to fund the founder's extra bond stays debited, matching the preserved totalBonded above)",
				preFp.CoinsTotal, postFp.CoinsTotal)
		}
	})

	t.Run("traffic_after_restart", func(t *testing.T) {
		w2, coin2 := fundedWallet(stepCtx(t), t, cli0, node0, coldRestartTrafficFunding)

		_, hash, err := w2.Split(cli0, coin2, coldRestartTrafficAmount, client.NewWallet().Pubkey())
		requireNoErr(t, err)
		requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	})
}

// TestScenarioColdRestartEpochs restarts the bootstrap node past the genesis
// epoch and confirms it refreezes the SAME committee the rest of the cluster
// does at the next boundary. With epochs enabled the committee is frozen at
// every boundary from the committed member set, so that set must survive the
// bootstrap restart: otherwise the restarted node re-seeds a founder-only set
// and freezes a divergent committee, a durable fork of the execution shard,
// routed reads, and BLS quorum resolution.
//
// TestScenarioColdRestart runs with epochs disabled and never crosses a
// boundary, so it cannot exercise the boundary freeze after a restart. This
// leg fills that gap: it reaches epoch >= 1, restarts the bootstrap node over
// its own data directory, crosses another boundary, and relies on the
// automatic teardown convergence check (registered by NewCluster) to assert
// every node — the restarted bootstrap included — agrees on the committed
// (round, fingerprint) after the post-restart boundary.
func TestScenarioColdRestartEpochs(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, coldRestartEpochsSize, harness.WithEpochLength(coldRestartEpochsLength))
	node0 := c.Node(0)

	// Reach epoch >= 1 before restarting, so the restart happens past the
	// genesis epoch, where the committed-set restore used to be skipped.
	waitNextBoundary(t, node0)

	coldRestartEpochsRestartBootstrap(t, c, node0)

	// Cross another boundary after the restart: this is the freeze that forks
	// if the committed member set did not survive the restart.
	waitNextBoundary(t, node0)
}

// coldRestartEpochsRestartBootstrap restarts the bootstrap node over its own
// data directory in bootstrap mode (the syncFrom argument is irrelevant for the
// bootstrap identity — see test/harness/node.go) and waits for it to become
// ready in its new journal segment, mirroring coldRestartPhaseC's bootstrap
// handling.
func coldRestartEpochsRestartBootstrap(t *testing.T, c *harness.Cluster, node0 *harness.Node) {
	t.Helper()

	newSegment := inSegmentAfter(node0)

	// Restart spawns a new process without stopping the old one (its contract
	// delegates that to the caller); stop first, or the new process loses the
	// storage lock to the still-live old one and dies at boot.
	requireNoErr(t, node0.Stop())
	requireNoErr(t, node0.Restart(""))
	if _, err := node0.WaitEvent(stepCtx(t), "node.ready", newSegment); err != nil {
		c.Dump(t)
		t.Fatalf("bootstrap node did not become ready after restart past a boundary: %v", err)
	}
}
