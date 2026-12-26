package scenarios

import (
	"crypto/ed25519"
	"encoding/hex"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

// refusalsScenarioSize is the validator count for TestScenarioRefusals.
const refusalsScenarioSize = 4

// refusalCase is a transaction every node must refuse, aimed at a coin whose owner
// did nothing wrong or made an ordinary mistake.
type refusalCase struct {
	name   string                                            // name says what the transaction does
	reason string                                            // reason is the verdict every node must publish
	submit func(t *testing.T, target refusalTarget) [32]byte // submit sends the transaction and returns its hash
}

// refusalTarget is the coin a refused transaction aims at.
type refusalTarget struct {
	cluster *harness.Cluster   // cluster is the network under test
	key     ed25519.PrivateKey // key is the owner's, to sign what the client library would not
	wallet  *client.Wallet     // wallet is the owner's view of the coin, refreshed by accepted payments only
	coin    [32]byte           // coin is the coin's object ID
}

// newRefusalTarget funds a coin for an owner of its own.
func newRefusalTarget(t *testing.T, c *harness.Cluster) refusalTarget {
	t.Helper()

	key := newHostileKey(t)
	w := client.NewWalletFromKey(key)

	return refusalTarget{cluster: c, key: key, wallet: w, coin: fundWallet(t, c.Client(0), c.Node(0), w)}
}

// TestScenarioRefusals proves that a refusal harms nobody. Each case has a real
// cluster refuse a transaction naming a coin, then checks on every node that the
// coin still holds what it held, and that its owner can spend it.
func TestScenarioRefusals(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, refusalsScenarioSize)

	for _, tc := range []refusalCase{
		{"a_transaction_sent_twice", "duplicate", submitTwice},
		{"a_version_already_spent", "version_conflict", submitStaleVersion},
		{"a_hash_that_is_not_the_content's", "authenticity_failed", submitTamperedHash},
		{"a_gas_coin_that_does_not_exist", "fee_rejected", submitWithMissingGas},
		{"a_stranger_paying_with_the_coin", "fee_rejected", submitStrangerPaying},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testRefusalHarmsNobody(t, c, tc)
		})
	}
}

// testRefusalHarmsNobody runs one case on a coin of its own.
func testRefusalHarmsNobody(t *testing.T, c *harness.Cluster, tc refusalCase) {
	t.Helper()

	cli := c.Client(0)
	target := newRefusalTarget(t, c)

	// A first payment gives the coin a past, which is what a stale version reaches for.
	requireOwnerCanSpend(t, c, cli, target.wallet, target.coin)

	hash := tc.submit(t, target)
	requireRefusedAll(t, c, hash, tc.reason)

	requireBalanceAll(t, c, target.coin, target.wallet.GetCoin(target.coin).Balance)
	requireOwnerCanSpend(t, c, cli, target.wallet, target.coin)
}

// requireRefusedAll waits until every alive node refuses hash for reason. It does
// not look at each node's first verdict: a replayed transaction was accepted once.
func requireRefusedAll(t *testing.T, c *harness.Cluster, hash [32]byte, reason string) {
	t.Helper()

	if err := c.WaitAll(stepCtx(t), "tx.committed", harness.Attr("tx", hex.EncodeToString(hash[:])),
		harness.Attr("success", false), harness.Attr("reason", reason)); err != nil {
		c.Dump(t)
		t.Fatalf("wait for every node to refuse %x with %q: %v", hash[:4], reason, err)
	}
}

// requireBalanceAll reads a coin on every alive node and compares its balance.
func requireBalanceAll(t *testing.T, c *harness.Cluster, coin [32]byte, want uint64) {
	t.Helper()

	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(coin)
		requireNoErr(t, err)
		if data == nil {
			t.Fatalf("node %d lost coin %x", n.Index, coin[:4])
		}

		obj, err := client.ParseObject(data)
		requireNoErr(t, err)

		if got := coinBalance(obj); got != want {
			t.Fatalf("node %d holds %d in coin %x after the refusal, want %d", n.Index, got, coin[:4], want)
		}
	}
}

// submitTwice pays a stranger from the coin, waits for the payment to be accepted
// everywhere, and sends the same bytes again.
func submitTwice(t *testing.T, target refusalTarget) [32]byte {
	t.Helper()

	node0 := target.cluster.Node(0)
	raw, hash := buildHostileTx(target.split(t, target.version()))
	transport := client.NewQUICTransport(node0.QUICAddr)

	_, err := transport.SubmitTx(raw)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, target.cluster, hash, true, "")
	requireNoErr(t, target.wallet.RefreshCoin(target.cluster.Client(0), target.coin))

	_, err = transport.SubmitTx(raw)
	requireNoErr(t, err)

	return hash
}

// submitStaleVersion pays from the coin at the version its last payment consumed.
func submitStaleVersion(t *testing.T, target refusalTarget) [32]byte {
	t.Helper()

	return submitHostile(t, target.cluster.Node(0), target.split(t, target.version()-1))
}

// submitTamperedHash pays from the coin under a hash that is not the transaction's.
// The attested shape carries it past ingress, which checks raw transactions only.
func submitTamperedHash(t *testing.T, target refusalTarget) [32]byte {
	t.Helper()

	raw, hash := buildTamperedHashTransferTx(target.key, target.coin, target.version(), randomID(t))

	_, err := client.NewQUICTransport(target.cluster.Node(0).QUICAddr).SubmitTx(genesis.WrapInATX(raw))
	requireNoErr(t, err)

	return hash
}

// submitWithMissingGas pays from the coin, with fees charged to a coin nobody has.
func submitWithMissingGas(t *testing.T, target refusalTarget) [32]byte {
	t.Helper()

	tx := target.split(t, target.version())
	gas := randomID(t)
	tx.gasCoin = gas[:]

	return submitHostile(t, target.cluster.Node(0), tx)
}

// submitStrangerPaying has a stranger spend its own coin and charge the fees to the
// target.
func submitStrangerPaying(t *testing.T, target refusalTarget) [32]byte {
	t.Helper()

	stranger := newRefusalTarget(t, target.cluster)

	tx := stranger.split(t, stranger.version())
	tx.gasCoin = target.coin[:]

	return submitHostile(t, target.cluster.Node(0), tx)
}

// version returns the coin's version as its owner last read it.
func (r refusalTarget) version() uint64 {
	return r.wallet.GetCoin(r.coin).Version
}

// split describes a payment out of the coin at version, which also pays its fees.
func (r refusalTarget) split(t *testing.T, version uint64) hostileTx {
	t.Helper()

	return hostileTx{
		key:     r.key,
		pod:     r.cluster.SystemPod(),
		fn:      "split",
		args:    genesis.EncodeSplitArgs(1000, randomID(t)),
		reps:    []uint16{0},
		gasCoin: r.coin[:],
		refs:    []genesis.ObjectRefData{{ID: r.coin, Version: version}},
	}
}
