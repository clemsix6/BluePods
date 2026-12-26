package scenarios

import (
	"context"
	"crypto/ed25519"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/pkg/client"
	"BluePods/pkg/daemon"
	"BluePods/test/harness"
)

const (
	// hostileScenarioSize is the validator count for TestScenarioHostileTransactions.
	// It exceeds aggReplication, so a replicated object always has non-holders.
	hostileScenarioSize = 5

	// hostileFunding is what each account of the scenario starts with, well above
	// every fee it pays.
	hostileFunding = uint64(1_000_000)
)

// TestScenarioHostileTransactions submits transactions an attacker would write to
// a real cluster: registrations whose args lie about their own length, transactions
// naming objects their sender does not own, wrappers carrying objects nobody
// attested, and one coin named twice. No node may stop, every node must reach the same verdict, and the owner
// of a named object must still be able to use it afterwards. The teardown invariants
// then check that every node ended in the same state.
func TestScenarioHostileTransactions(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, hostileScenarioSize)
	node0 := c.Node(0)
	cli := c.Client(0)

	t.Run("lying_registration_args_do_not_stop_a_node", func(t *testing.T) {
		testLyingRegistrationArgs(t, c, cli, node0)
	})

	t.Run("naming_a_foreign_coin_does_not_freeze_it", func(t *testing.T) {
		testForeignCoinStaysUsable(t, c, cli, node0)
	})

	t.Run("naming_a_foreign_replicated_object_does_not_freeze_it", func(t *testing.T) {
		testForeignReplicatedObjectStaysUsable(t, c, cli, node0)
	})

	t.Run("failed_call_does_not_freeze_a_replicated_object", func(t *testing.T) {
		testFailedCallOnReplicatedObject(t, c, cli, node0)
	})

	t.Run("forged_wrapper_is_refused_and_does_not_burn_the_transaction", func(t *testing.T) {
		testForgedWrapperIsRefused(t, c, cli, node0)
	})

	t.Run("deletion_stands_only_if_the_call_succeeds", func(t *testing.T) {
		testDeletionBesideACall(t, c, cli, node0)
	})

	t.Run("naming_one_coin_twice_creates_no_money", func(t *testing.T) {
		testDoubledReferenceIsRefused(t, c, cli, node0)
	})
}

// testLyingRegistrationArgs submits free registrations whose length prefixes
// announce more bytes than a u32 offset can address, one field further each time,
// then two that are whole but name no usable address.
// Every node decodes them at commit, so every node must survive them, refuse them
// without admitting a validator that would be elected to hold objects, and commit an
// ordinary payment next.
func testLyingRegistrationArgs(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	attacker, _ := generateRawKey(t)

	for i, args := range [][]byte{
		{0xFF, 0xFF, 0xFF, 0xFF},
		{0xFC, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0xFF, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0, 0, 0, 0, 0xF8, 0xFF, 0xFF, 0xFF},
		{0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0xF0, 0xFF, 0xFF, 0xFF},
		make([]byte, 12),                                                               // whole, with no address and no key
		genesis.EncodeRegisterValidatorArgs(make([]byte, 1<<16), nil, nil, [32]byte{}), // an address no record can hold
	} {
		hash := submitHostile(t, c.Node(i%hostileScenarioSize), hostileTx{key: attacker, pod: cli.SystemPod(),
			fn: "register_validator", args: args, reps: []uint16{0}})
		requireVerdictAll(stepCtx(t), t, c, hash, false, "malformed_args")
	}

	for i := 0; i < hostileScenarioSize; i++ {
		status, err := c.Client(i).Status()
		requireNoErr(t, err)
		if int(status.Validators) != hostileScenarioSize {
			t.Fatalf("node %d counts %d validators, want %d", i, status.Validators, hostileScenarioSize)
		}
	}

	if alive := len(c.Alive()); alive != hostileScenarioSize {
		t.Fatalf("%d nodes still run, want %d", alive, hostileScenarioSize)
	}

	w, coin := fundedWallet(stepCtx(t), t, cli, node0, hostileFunding)
	requireOwnerCanSpend(t, c, cli, w, coin)
}

// testForeignCoinStaysUsable names a victim's coin in every kind of transaction
// every node rejects. The victim then spends the coin at the version it knew
// before the attack: a rejected transaction may not even invalidate that.
func testForeignCoinStaysUsable(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	victim, coin := fundedWallet(stepCtx(t), t, cli, node0, hostileFunding)

	key := newHostileKey(t)
	attacker := client.NewWalletFromKey(key)
	own := fundWallet(t, cli, node0, attacker)
	gas := fundWallet(t, cli, node0, attacker)

	steal := genesis.EncodeSplitArgs(1, attacker.Pubkey())
	pod := cli.SystemPod()

	attacks := []struct {
		name   string                                              // name is the attack
		build  func(foreign, mine genesis.ObjectRefData) hostileTx // build writes it against the current versions
		reason string                                              // reason is the verdict every node must reach
	}{
		{"split", func(foreign, _ genesis.ObjectRefData) hostileTx {
			return hostileTx{pod: pod, fn: "split", args: steal, reps: []uint16{0}, gasCoin: gas[:], refs: []genesis.ObjectRefData{foreign}}
		}, "ownership"},
		{"merge into my own coin", func(foreign, mine genesis.ObjectRefData) hostileTx {
			return hostileTx{pod: pod, fn: "merge", gasCoin: gas[:], refs: []genesis.ObjectRefData{mine, foreign}}
		}, "ownership"},
		{"split without a gas coin", func(foreign, _ genesis.ObjectRefData) hostileTx {
			return hostileTx{pod: pod, fn: "split", args: steal, reps: []uint16{0}, refs: []genesis.ObjectRefData{foreign}}
		}, "fee_rejected"},
		{"free registration", func(foreign, _ genesis.ObjectRefData) hostileTx {
			return hostileTx{pod: pod, fn: "register_validator", args: make([]byte, 12), reps: []uint16{0}, refs: []genesis.ObjectRefData{foreign}}
		}, "ownership"},
		{"transfer", func(foreign, _ genesis.ObjectRefData) hostileTx {
			return hostileTx{gasCoin: gas[:], refs: []genesis.ObjectRefData{foreign}, ops: []genesis.DeclaredOp{transferTo(coin, attacker.Pubkey())}}
		}, "declared_ops"},
		{"valid transfer of my own coin", func(foreign, mine genesis.ObjectRefData) hostileTx {
			return hostileTx{gasCoin: gas[:], refs: []genesis.ObjectRefData{mine, foreign}, ops: []genesis.DeclaredOp{transferTo(own, attacker.Pubkey())}}
		}, "declared_ops"},
	}

	for i, attack := range attacks {
		tx := attack.build(
			genesis.ObjectRefData{ID: coin, Version: victim.GetCoin(coin).Version},
			genesis.ObjectRefData{ID: own, Version: attacker.GetCoin(own).Version},
		)
		tx.key = key

		hash := submitHostile(t, c.Node(i%hostileScenarioSize), tx)
		t.Logf("attack %q: tx %x", attack.name, hash[:4])

		requireVerdictAll(stepCtx(t), t, c, hash, false, attack.reason)
		requireOwnerCanSpend(t, c, cli, victim, coin)
	}
}

// testForeignReplicatedObjectStaysUsable has an attacker overwrite, delete, and
// transfer a replicated object it does not own, with genuine attestations: any
// client can collect them. Every node must reject each attempt, holder or not, and
// the owner must still be able to write to the object.
func testForeignReplicatedObjectStaysUsable(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	owner, ownerGas, objectID := createShardedObject(t, c, cli, node0, "before")
	attacker, gas := fundedWallet(stepCtx(t), t, cli, node0, hostileFunding)

	before, err := cli.GetObject(objectID)
	requireNoErr(t, err)

	hash, err := attacker.SetObject(cli, objectID, []byte("overwritten"), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "ownership")

	hash, err = attacker.DeleteObject(cli, objectID, gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "declared_ops")

	hash, err = attacker.TransferObject(cli, objectID, attacker.Pubkey(), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "declared_ops")

	after, err := cli.GetObject(objectID)
	requireNoErr(t, err)
	if after.Version != before.Version || after.Owner != owner.Pubkey() || string(after.Content) != string(before.Content) {
		t.Fatalf("rejected transactions changed the object: before %+v, after %+v", before, after)
	}

	requireOwnerCanWrite(t, c, cli, owner, ownerGas, objectID)
}

// testFailedCallOnReplicatedObject has an owner call a function the pod does not
// have, naming a replicated object. Only the holders execute and learn that the
// call failed, so the other nodes record a success: the version must advance on
// both sides alike, or the owner's next transaction would be refused somewhere.
func testFailedCallOnReplicatedObject(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	gas := fundWallet(t, cli, node0, owner)

	objectID, created, err := owner.CreateObject(cli, aggReplication, []byte("before"), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, created, true, "")
	waitHolders(stepCtx(t), t, c, objectID, aggReplication)

	before, err := cli.GetObject(objectID)
	requireNoErr(t, err)

	rawTx, hash := buildHostileTx(hostileTx{key: key, pod: cli.SystemPod(), fn: "no_such_function", gasCoin: gas[:],
		refs: []genesis.ObjectRefData{{ID: objectID, Version: before.Version}}})

	d, err := daemon.New([]string{node0.QUICAddr})
	requireNoErr(t, err)
	_, err = d.SubmitTransaction(stepCtx(t), rawTx)
	requireNoErr(t, err)

	requireFailedOnHoldersOnly(stepCtx(t), t, c, hash, objectID)
	requireOwnerCanWrite(t, c, cli, owner, gas, objectID)
}

// testDeletionBesideACall declares a coin deleted beside a pod call. When the call
// fails the coin must survive on every node, so its owner can still spend it. When a
// merge empties the coin and succeeds, it must leave every node. The teardown
// invariants then check that both paths accounted for its deposit.
func testDeletionBesideACall(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	kept, source, gas := fundWallet(t, cli, node0, owner), fundWallet(t, cli, node0, owner), fundWallet(t, cli, node0, owner)

	deleting := func(fn string) hostileTx {
		return hostileTx{key: key, pod: cli.SystemPod(), fn: fn, gasCoin: gas[:], deleted: source[:],
			refs: []genesis.ObjectRefData{currentRef(t, cli, kept), currentRef(t, cli, source)}}
	}

	failed := submitHostile(t, node0, deleting("no_such_function"))
	requireVerdictAll(stepCtx(t), t, c, failed, false, "execution_error")
	requireNoErr(t, owner.RefreshCoin(cli, source))
	requireOwnerCanSpend(t, c, cli, owner, source)

	merged := submitHostile(t, node0, deleting("merge"))
	requireVerdictAll(stepCtx(t), t, c, merged, true, "")

	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(source)
		requireNoErr(t, err)
		if data != nil {
			t.Fatalf("node %d still stores the deleted coin", n.Index)
		}
	}
	requireNoErr(t, owner.RefreshCoin(cli, kept))
	requireOwnerCanSpend(t, c, cli, owner, kept)
}

// requireFailedOnHoldersOnly asserts the nodes storing id recorded a failed
// execution of hash and every other node, which never ran it, a success.
func requireFailedOnHoldersOnly(ctx context.Context, t *testing.T, c *harness.Cluster, hash, id [32]byte) {
	t.Helper()

	verdicts := collectVerdicts(ctx, t, c, hash)

	holders := 0
	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(id)
		requireNoErr(t, err)

		want := verdictString(true, "")
		if data != nil {
			holders++
			want = verdictString(false, "execution_error")
		}

		if verdicts[n.Index] != want {
			t.Fatalf("node %d (holder: %v): want %s, verdicts are %v", n.Index, data != nil, want, verdicts)
		}
	}

	if holders == 0 || holders == len(c.Alive()) {
		t.Fatalf("%d of %d nodes hold the object, the step needs both kinds", holders, len(c.Alive()))
	}
}

// requireOwnerCanSpend splits a wallet's coin at the version the wallet last knew
// and refreshes it, asserting every node accepted the split.
func requireOwnerCanSpend(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, coin [32]byte) {
	t.Helper()

	_, hash, err := w.Split(cli, coin, 1000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	requireNoErr(t, w.RefreshCoin(cli, coin))
}

// requireOwnerCanWrite overwrites a replicated object as its owner and asserts
// every node accepted it and the new content is what clients read.
func requireOwnerCanWrite(t *testing.T, c *harness.Cluster, cli *client.Client, w *client.Wallet, gas, id [32]byte) {
	t.Helper()

	const content = "after"

	hash, err := w.SetObject(cli, id, []byte(content), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(id)
		requireNoErr(t, err)
		if data == nil {
			continue
		}

		obj, err := client.ParseObject(data)
		requireNoErr(t, err)
		if string(obj.Content[len(obj.Content)-len(content):]) != content {
			t.Fatalf("node %d holds %q, want the owner's write", n.Index, obj.Content)
		}
	}
}

// newHostileKey returns a key the scenario can sign hand-built transactions with.
func newHostileKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()

	key, _ := generateRawKey(t)

	return key
}

// fundWallet gives an existing wallet one more coin and returns its ID.
func fundWallet(t *testing.T, cli *client.Client, n *harness.Node, w *client.Wallet) [32]byte {
	t.Helper()

	coin, hash, err := cli.Faucet(w.Pubkey(), hostileFunding)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, n, hash)
	requireNoErr(t, w.RefreshCoin(cli, coin))

	return coin
}

// transferTo builds the declared operation that hands an object to a key.
func transferTo(id, owner [32]byte) genesis.DeclaredOp {
	return genesis.DeclaredOp{Kind: reparentOpKind, ObjectID: id[:], TargetKind: keyRootKind, Target: owner[:]}
}

// hostileTx describes a correctly signed transaction whose content the client
// library would never produce.
type hostileTx struct {
	key     ed25519.PrivateKey      // key signs the transaction
	pod     [32]byte                // pod is the called pod, zero for declared operations
	fn      string                  // fn is the pod function, empty for declared operations
	args    []byte                  // args are the encoded arguments
	reps    []uint16                // reps are the created objects' replication factors
	maxGas  uint64                  // maxGas is the declared gas budget, zero for the client library's
	gasCoin []byte                  // gasCoin pays the fee, nil when absent
	refs    []genesis.ObjectRefData // refs are the mutable references
	deleted []byte                  // deleted is the declared deletion set
	ops     []genesis.DeclaredOp    // ops are the declared operations
	terms   *genesis.Terms          // terms are the last epoch and the nonce, nil for farTerms
}

// buildHostileTx signs a hostile transaction. Returns the tx bytes and hash.
func buildHostileTx(tx hostileTx) ([]byte, [32]byte) {
	maxGas := tx.maxGas
	if maxGas == 0 {
		maxGas = 1000
	}

	terms := farTerms()
	if tx.terms != nil {
		terms = *tx.terms
	}

	pub := tx.key.Public().(ed25519.PublicKey)
	unsigned := genesis.BuildUnsignedTxBytesSponsored(pub, tx.pod, tx.fn, tx.args, tx.reps, maxGas,
		tx.gasCoin, tx.refs, nil, terms, tx.deleted, tx.ops)
	hash := blake3.Sum256(unsigned)

	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableSponsored(builder, pub, tx.pod, tx.fn, tx.args, tx.reps, maxGas,
		tx.gasCoin, hash, ed25519.Sign(tx.key, hash[:]), tx.refs, nil, terms, nil, tx.deleted, tx.ops))

	return builder.FinishedBytes(), hash
}

// submitHostile signs a hostile transaction and submits it to one node, which
// must accept it: these are well-formed, and only the commit path can judge them.
func submitHostile(t *testing.T, n *harness.Node, tx hostileTx) [32]byte {
	t.Helper()

	raw, hash := buildHostileTx(tx)

	_, err := client.NewQUICTransport(n.QUICAddr).SubmitTx(raw)
	requireNoErr(t, err)

	return hash
}
