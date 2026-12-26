package scenarios

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// sponsoredScenarioSize is the validator count for TestScenarioSponsored.
	sponsoredScenarioSize = 5

	// sponsoredEpochLength makes boundaries land often enough to outlive a
	// transaction, and leaves one time to commit in the epoch it was signed for.
	sponsoredEpochLength = 50
)

// TestScenarioSponsored drives a 5-node cluster through sponsored
// transactions: a sender who owns the operated coin but has a distinct
// sponsor pay gas from its own coin (the sender's signature authorizes the
// operation, the sponsor's co-signature binds fee_payer/valid_until). It then
// follows the lifetime every transaction has, sponsored or not: the same request
// signed twice commits twice, a transaction sent again once its last epoch is over is
// refused by nodes that no longer remember it, and a last epoch already past or too
// far ahead costs nothing to anyone.
//
// Teardown is still red on the per-node supply identity: the default stake
// setup's non-founder registrations each stamp a storage deposit no coin
// pays (+1000 per registration), inflating the supply term — the same
// circumstance as every other 5-node functional scenario in this corpus.
func TestScenarioSponsored(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, sponsoredScenarioSize, harness.WithEpochLength(sponsoredEpochLength))
	node0 := c.Node(0)
	cli := c.Client(0)

	t.Run("sponsored_success", func(t *testing.T) {
		testSponsoredSuccess(t, c, cli, node0)
	})

	t.Run("same_request_signed_twice", func(t *testing.T) {
		testSameRequestTwice(t, c, cli, node0)
	})

	t.Run("replay_after_last_epoch_refused", func(t *testing.T) {
		testReplayAfterLastEpoch(t, c, cli, node0)
	})

	t.Run("expired_refused", func(t *testing.T) {
		testOutsideLifetimeRefused(t, c, cli, node0, 0, "expired")
	})

	t.Run("too_far_ahead_refused", func(t *testing.T) {
		testOutsideLifetimeRefused(t, c, cli, node0, 1_000_000, "valid_until_too_far")
	})
}

// testSponsoredSuccess has a sender transfer its own coin to a fresh
// recipient while a separate sponsor pays gas from its own coin. It confirms
// the doubly-signed transaction commits successfully on every node, that
// fees.deducted names the SPONSOR's coin (never the sender's), that the
// sponsor's coin balance drops by exactly the deducted fee, and that the
// sender's coin carries only the transfer's effect (new owner, untouched
// balance) with no fee trace on it at all.
func testSponsoredSuccess(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	const funding = uint64(1_000_000)

	sender, coinID := fundedWallet(stepCtx(t), t, cli, node0, funding)
	sponsor, gasCoin := fundedWallet(stepCtx(t), t, cli, node0, funding)
	recipient := client.NewWallet()
	recipientPub := recipient.Pubkey()

	op := client.SponsoredOp{
		Operations:  []genesis.DeclaredOp{{Kind: reparentOpKind, ObjectID: coinID[:], TargetKind: keyRootKind, Target: recipientPub[:]}},
		MutableRefs: []genesis.ObjectRefData{{ID: coinID, Version: sender.GetCoin(coinID).Version}},
	}

	signed, err := sender.SignSponsoredOp(op, sponsor.Pubkey(), gasCoin, genesis.MaxTxLifetime)
	requireNoErr(t, err)

	hash, err := sponsor.SubmitSponsored(cli, signed)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	ev, err := node0.WaitEvent(stepCtx(t), "fees.deducted",
		harness.Attr("tx", hex.EncodeToString(hash[:])),
		harness.Attr("coin", hex.EncodeToString(gasCoin[:])),
		harness.Attr("covered", true))
	requireNoErr(t, err)

	fee, ok := ev.Attrs["amount"].(float64)
	if !ok || fee <= 0 {
		t.Fatalf("fees.deducted carries no positive amount: %v", ev.Attrs)
	}

	requireNoErr(t, sponsor.RefreshCoin(cli, gasCoin))
	if got, want := sponsor.GetCoin(gasCoin).Balance, funding-uint64(fee); got != want {
		t.Fatalf("sponsor gas coin balance after sponsored transfer: got %d, want %d (funding %d - fee %d)",
			got, want, funding, uint64(fee))
	}

	obj, err := cli.GetObject(coinID)
	requireNoErr(t, err)
	if obj.Owner != recipientPub {
		t.Fatalf("sponsored transfer did not move ownership: got %x, want recipient %x", obj.Owner[:8], recipientPub[:8])
	}
	if coinBalance(obj) != funding {
		t.Fatalf("sender coin balance after sponsored transfer: got %d, want unchanged %d (fees must land on the sponsor, not the sender)",
			coinBalance(obj), funding)
	}
}

// testSameRequestTwice creates the same object twice from the same coin. Nothing but
// the nonce tells the two transactions apart, and both must commit.
func testSameRequestTwice(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	owner, gas := fundedWallet(stepCtx(t), t, cli, node0, 1_000_000)

	first, firstHash, err := owner.CreateObject(cli, 0, []byte("twice"), gas)
	requireNoErr(t, err)
	second, secondHash, err := owner.CreateObject(cli, 0, []byte("twice"), gas)
	requireNoErr(t, err)

	requireVerdictAll(stepCtx(t), t, c, firstHash, true, "")
	requireVerdictAll(stepCtx(t), t, c, secondHash, true, "")

	for _, id := range [][32]byte{first, second} {
		requireUnchangedOwner(t, cli, id, owner.Pubkey())
	}
}

// testReplayAfterLastEpoch commits a transaction, waits until every node has passed
// its last epoch, and sends the same bytes again. It names no object version, and the
// nodes have forgotten it: its date alone must stop it, on every node, without
// touching the coin that paid the first time.
func testReplayAfterLastEpoch(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	gas := fundWallet(t, cli, node0, owner)

	status, err := cli.Status()
	requireNoErr(t, err)
	last := status.Epoch + 1

	pubkey := owner.Pubkey()
	raw, hash := buildHostileTx(hostileTx{key: key, pod: cli.SystemPod(), fn: "create_object", reps: []uint16{0}, gasCoin: gas[:],
		args: append(binary.LittleEndian.AppendUint16(pubkey[:], 0), borshBytes([]byte("once"))...), terms: &genesis.Terms{ValidUntil: last}})
	node := client.NewQUICTransport(node0.QUICAddr)

	_, err = node.SubmitTx(raw)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	requireNoErr(t, owner.RefreshCoin(cli, gas))
	paid := owner.GetCoin(gas).Balance

	ctx, cancel := context.WithTimeout(context.Background(), epochsBoundaryTimeout)
	defer cancel()
	requireNoErr(t, c.WaitAll(ctx, "epoch.transitioned", harness.AttrGE("epoch", last+1)))

	_, err = node.SubmitTx(raw)
	requireNoErr(t, err)
	for _, n := range c.Alive() {
		_, err := n.WaitEvent(stepCtx(t), "tx.committed",
			harness.Attr("tx", hex.EncodeToString(hash[:])), harness.Attr("reason", "expired"))
		requireNoErr(t, err)
	}

	requireNoErr(t, owner.RefreshCoin(cli, gas))
	if got := owner.GetCoin(gas).Balance; got != paid {
		t.Fatalf("the replay moved the gas coin from %d to %d", paid, got)
	}
}

// testOutsideLifetimeRefused submits a sponsored transfer whose last epoch is already
// over, or further ahead than the network allows. Every node must refuse it for that
// reason, and neither the sender's coin nor the sponsor's gas coin may move: the check
// runs before any fee.
func testOutsideLifetimeRefused(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node, validUntil uint64, reason string) {
	t.Helper()

	const funding = uint64(1_000_000)

	sender, coinID := fundedWallet(stepCtx(t), t, cli, node0, funding)
	sponsor, gasCoin := fundedWallet(stepCtx(t), t, cli, node0, funding)
	recipient := client.NewWallet()
	recipientPub := recipient.Pubkey()

	op := client.SponsoredOp{
		Operations:  []genesis.DeclaredOp{{Kind: reparentOpKind, ObjectID: coinID[:], TargetKind: keyRootKind, Target: recipientPub[:]}},
		MutableRefs: []genesis.ObjectRefData{{ID: coinID, Version: sender.GetCoin(coinID).Version}},
	}

	signed, err := sender.SignSponsoredOp(op, sponsor.Pubkey(), gasCoin, validUntil)
	requireNoErr(t, err)

	hash, err := sponsor.SubmitSponsored(cli, signed)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, reason)

	requireUnchangedOwner(t, cli, coinID, sender.Pubkey())

	obj, err := cli.GetObject(coinID)
	requireNoErr(t, err)
	if coinBalance(obj) != funding {
		t.Fatalf("rejected sponsored tx changed the sender coin balance: got %d, want unchanged %d", coinBalance(obj), funding)
	}

	requireNoErr(t, sponsor.RefreshCoin(cli, gasCoin))
	if got := sponsor.GetCoin(gasCoin).Balance; got != funding {
		t.Fatalf("rejected sponsored tx charged the sponsor's gas coin: got %d, want unchanged %d", got, funding)
	}
}
