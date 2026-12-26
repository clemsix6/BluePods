package scenarios

import (
	"encoding/binary"
	"encoding/hex"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

// TestScenarioFees drives a 5-node cluster through the fee rules: full
// deduction visible through fees.deducted events and balance reads, a split
// whose amount exceeds the coin's balance failing execution rather than fee
// deduction, a version conflict paying like the call it is, the
// underfunded-gas-coin rejection with its partial amount
// pooled and the per-node supply identity asserted right after, the
// three gas-coin validation rejections (missing, not owned, not a
// singleton), and the declared gas budget, which stops a pod that exceeds
// it, is refused when it is out of bounds and is paid in full by a call
// that names no object, since every node runs it.
//
// The execution_error step's before/after Fingerprint delta holds, because a
// failed created-object transaction pools its already-debited storage
// portion into the epoch fee pool instead of dropping it. The underfunded
// step's per-node supply identity also holds: the four non-founder
// registrations stamp a zero deposit rather than inflating it, and the
// execution_error step pools its storage fee rather than deflating it.
func TestScenarioFees(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, 5)
	node0 := c.Node(0)
	cli := c.Client(0)

	t.Run("full_deduction", func(t *testing.T) {
		testFullDeduction(t, c, cli, node0)
	})

	t.Run("split_exceeds_balance_is_execution_error", func(t *testing.T) {
		testSplitExceedsBalance(t, c, cli, node0)
	})

	t.Run("version_conflict_pays", func(t *testing.T) {
		testVersionConflictPays(t, c, cli, node0)
	})

	t.Run("underfunded_gas_coin_pools_partial", func(t *testing.T) {
		testUnderfundedGasCoin(t, c, cli, node0)
	})

	t.Run("gas_coin_missing", func(t *testing.T) {
		testGasCoinMissing(t, c, cli, node0)
	})

	t.Run("gas_coin_not_owned", func(t *testing.T) {
		testGasCoinNotOwned(t, c, cli, node0)
	})

	t.Run("gas_coin_not_singleton", func(t *testing.T) {
		testGasCoinNotSingleton(t, c, cli, node0)
	})

	t.Run("gas_budget_is_enforced", func(t *testing.T) {
		testGasBudget(t, c, cli, node0)
	})
}

// testFullDeduction splits a well-funded coin and confirms the fee flow: a
// fees.deducted event with covered=true, and the source balance reduced by
// exactly split amount plus the event's deducted fee.
func testFullDeduction(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	const funding, splitAmount = uint64(1_000_000), uint64(100_000)

	w, coinID := fundedWallet(stepCtx(t), t, cli, node0, funding)
	recipient := client.NewWallet()

	_, hash, err := w.Split(cli, coinID, splitAmount, recipient.Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	ev, err := node0.WaitEvent(stepCtx(t), "fees.deducted",
		harness.Attr("tx", hex.EncodeToString(hash[:])), harness.Attr("covered", true))
	requireNoErr(t, err)

	fee, ok := ev.Attrs["amount"].(float64)
	if !ok || fee <= 0 {
		t.Fatalf("fees.deducted carries no positive amount: %v", ev.Attrs)
	}

	requireNoErr(t, w.RefreshCoin(cli, coinID))

	got := w.GetCoin(coinID).Balance
	want := funding - splitAmount - uint64(fee)
	if got != want {
		t.Fatalf("source balance after split: got %d, want %d (funding %d - split %d - fee %d)",
			got, want, funding, splitAmount, uint64(fee))
	}
}

// testSplitExceedsBalance funds a coin and submits a split whose amount
// equals the coin's FULL pre-fee balance. Protocol-level fee deduction
// (internal/consensus/commit.go deductFees) runs before execution and
// strictly reduces the coin, and pods/pod-system/src/functions/split's
// execute checks source.balance < args.amount against that POST-fee balance
// (internal/state's resolveMutableObjects reads a mutable ref fresh from
// local state rather than trusting a stale ATX-supplied snapshot), so an
// amount equal to the PRE-fee balance always exceeds what remains and the
// pod rejects with ERR_INSUFFICIENT_BALANCE regardless of the exact fee
// value. Confirms the typed execution_error verdict on every node, that the
// fee still landed (fee deduction is unconditional and precedes the WASM
// call), that no new coin was ever created (the pod's ExecuteResult::err
// short-circuits before building one), and that the owner can still spend the
// coin the failed split named.
func testSplitExceedsBalance(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	const funding = uint64(100_000)

	w, coinID := fundedWallet(stepCtx(t), t, cli, node0, funding)
	recipient := client.NewWallet()

	before, err := cli.Fingerprint()
	requireNoErr(t, err)

	newCoinID, hash, err := w.Split(cli, coinID, funding, recipient.Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "execution_error")

	ev, err := node0.WaitEvent(stepCtx(t), "fees.deducted",
		harness.Attr("tx", hex.EncodeToString(hash[:])), harness.Attr("covered", true))
	requireNoErr(t, err)

	fee, ok := ev.Attrs["amount"].(float64)
	if !ok || fee <= 0 {
		t.Fatalf("fees.deducted carries no positive amount: %v", ev.Attrs)
	}

	requireNoErr(t, w.RefreshCoin(cli, coinID))
	if got, want := w.GetCoin(coinID).Balance, funding-uint64(fee); got != want {
		t.Fatalf("source balance after failed split: got %d, want %d (funding %d - fee %d; the split itself never applied)",
			got, want, funding, uint64(fee))
	}

	data, err := client.NewQUICTransport(node0.QUICAddr).GetObjectLocal(newCoinID)
	requireNoErr(t, err)
	if data != nil {
		t.Fatalf("failed split created a new coin anyway: %x", newCoinID[:4])
	}

	// The fee's storage component (calculateTxFeeSplit, sized off the tx's
	// DECLARED created_objects_replication regardless of outcome) is debited
	// from the coin unconditionally, before execution. On success it becomes a
	// locked deposit inside applyCreatedObjects (internal/state/state.go); on
	// this failed pod execution no object is created, so the commit fee path
	// pools the storage portion into the epoch fee pool like the consumed
	// portion instead of dropping it. So what left the coin equals what
	// deposits+feesInFlight gained: the identity is exact on the execution_error
	// path.
	after, err := cli.Fingerprint()
	requireNoErr(t, err)

	coinsLost := before.CoinsTotal - after.CoinsTotal
	accountedFor := (after.Deposits - before.Deposits) + (after.FeesInFlight - before.FeesInFlight)
	if accountedFor != coinsLost {
		t.Fatalf("failed-execution fee not fully accounted: coin lost %d, deposits+fees_in_flight only gained %d",
			coinsLost, accountedFor)
	}

	_, retryHash, err := w.Split(cli, coinID, 1000, recipient.Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, retryHash, true, "")
}

// testVersionConflictPays splits a coin twice from the same version. The second split
// loses, and must still cost what the first did, on every node: otherwise anyone could
// fill the network with stale transactions for nothing. The owner then reads the coin
// again and spends it.
func testVersionConflictPays(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	const amount = uint64(1000)

	w, coinID := fundedWallet(stepCtx(t), t, cli, node0, 1_000_000)
	stale := *w.GetCoin(coinID)

	_, hash, err := w.Split(cli, coinID, amount, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	requireNoErr(t, w.RefreshCoin(cli, coinID))

	current := *w.GetCoin(coinID)
	price := stale.Balance - amount - current.Balance

	*w.GetCoin(coinID) = stale
	lost, hash, err := w.Split(cli, coinID, amount, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "version_conflict")
	requireCoinBalanceEverywhere(t, c, coinID, current.Balance-price)

	data, err := client.NewQUICTransport(node0.QUICAddr).GetObjectLocal(lost)
	requireNoErr(t, err)
	if data != nil {
		t.Fatalf("a conflicting split created a coin anyway: %x", lost[:4])
	}

	requireNoErr(t, w.RefreshCoin(cli, coinID))
	_, hash, err = w.Split(cli, coinID, amount, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
}

// testUnderfundedGasCoin funds a coin with 1 unit (below any fee), attempts a
// split, and asserts the typed fee_rejected verdict on every node, the
// partial (covered=false) deduction event, and the supply identity on every
// node afterwards: the drained unit must enter the epoch pool instead of
// vanishing. The identity holds: the four non-founder registrations stamp a
// zero deposit rather than inflating it, and the execution_error step just
// before this one pools its storage fee rather than deflating it.
func testUnderfundedGasCoin(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	w, coinID := fundedWallet(stepCtx(t), t, cli, node0, 1)
	recipient := client.NewWallet()

	_, hash, err := w.Split(cli, coinID, 1, recipient.Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, false, "fee_rejected")

	_, err = node0.WaitEvent(stepCtx(t), "fees.deducted",
		harness.Attr("tx", hex.EncodeToString(hash[:])), harness.Attr("covered", false))
	requireNoErr(t, err)

	requireSupplyIdentity(t, c)
}

// testGasCoinMissing submits a transfer whose gas coin does not exist:
// fee_rejected on every node, and the operated coin untouched.
func testGasCoinMissing(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	priv, sender := generateRawKey(t)

	coinID, faucetHash, err := cli.Faucet(sender, 1_000_000)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, faucetHash)

	obj, err := cli.GetObject(coinID)
	requireNoErr(t, err)

	fakeGas := randomID(t)
	txBytes, hash := buildSignedTransferTxWithGasCoin(priv, coinID, obj.Version, fakeGas, randomID(t))

	_, err = client.NewQUICTransport(node0.QUICAddr).SubmitTx(txBytes)
	requireNoErr(t, err) // structurally valid; the gas coin check is commit-time

	requireVerdictAll(stepCtx(t), t, c, hash, false, "fee_rejected")
	requireUnchangedOwner(t, cli, coinID, sender)
}

// testGasCoinNotOwned has a sender pay gas from another wallet's coin:
// fee_rejected on every node, and the operated coin untouched.
func testGasCoinNotOwned(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	alicePriv, alice := generateRawKey(t)
	_, bob := generateRawKey(t)

	aliceCoin, aliceFaucet, err := cli.Faucet(alice, 1_000_000)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, aliceFaucet)

	bobCoin, bobFaucet, err := cli.Faucet(bob, 1_000_000)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, bobFaucet)

	obj, err := cli.GetObject(aliceCoin)
	requireNoErr(t, err)

	txBytes, hash := buildSignedTransferTxWithGasCoin(alicePriv, aliceCoin, obj.Version, bobCoin, randomID(t))

	_, err = client.NewQUICTransport(node0.QUICAddr).SubmitTx(txBytes)
	requireNoErr(t, err)

	requireVerdictAll(stepCtx(t), t, c, hash, false, "fee_rejected")
	requireUnchangedOwner(t, cli, aliceCoin, alice)
}

// testGasCoinNotSingleton uses a replicated (replication 3) object as the gas
// coin: fee_rejected on every node (holders reject it as non-singleton,
// non-holders as not found; both are commit-time fee rejections).
func testGasCoinNotSingleton(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	w, gasCoin := fundedWallet(stepCtx(t), t, cli, node0, 1_000_000)

	objectID, createHash, err := w.CreateObject(cli, 3, []byte("not-a-coin"), gasCoin)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, createHash, true, "")

	priv, sender := generateRawKey(t)

	coinID, faucetHash, err := cli.Faucet(sender, 1_000_000)
	requireNoErr(t, err)
	requireCommittedSuccess(stepCtx(t), t, node0, faucetHash)

	obj, err := cli.GetObject(coinID)
	requireNoErr(t, err)

	txBytes, hash := buildSignedTransferTxWithGasCoin(priv, coinID, obj.Version, objectID, randomID(t))

	_, err = client.NewQUICTransport(node0.QUICAddr).SubmitTx(txBytes)
	requireNoErr(t, err)

	requireVerdictAll(stepCtx(t), t, c, hash, false, "fee_rejected")
	requireUnchangedOwner(t, cli, coinID, sender)
}

// requireUnchangedOwner asserts a coin still belongs to owner after a
// rejected mutation attempt.
func requireUnchangedOwner(t *testing.T, cli *client.Client, coinID, owner [32]byte) {
	t.Helper()

	obj, err := cli.GetObject(coinID)
	requireNoErr(t, err)
	if obj.Owner != owner {
		t.Fatalf("rejected tx changed the coin owner: got %x, want %x", obj.Owner[:8], owner[:8])
	}
}

// testGasBudget creates an object under three budgets. The smallest one allowed
// cannot cover the work, so every node stops the pod at the same instruction and
// fails the call. One past the cap is refused before anything runs. The client
// library's covers it.
func testGasBudget(t *testing.T, c *harness.Cluster, cli *client.Client, node0 *harness.Node) {
	t.Helper()

	key := newHostileKey(t)
	owner := client.NewWalletFromKey(key)
	gas := fundWallet(t, cli, node0, owner)
	params := consensus.DefaultFeeParams()

	pubkey := owner.Pubkey()
	args := append(binary.LittleEndian.AppendUint16(pubkey[:], aggReplication), borshBytes(make([]byte, 4000))...)
	create := hostileTx{key: key, pod: cli.SystemPod(), fn: "create_object", args: args, reps: []uint16{aggReplication}, gasCoin: gas[:]}

	for _, tc := range []struct {
		budget uint64 // budget is the declared max_gas
		reason string // reason is the verdict every node must reach, empty for a success
	}{
		{params.MinGas, "execution_error"},
		{params.MaxGas + 1, "fee_rejected"},
		{0, ""},
	} {
		create.maxGas = tc.budget
		hash := submitHostile(t, node0, create)
		requireVerdictAll(stepCtx(t), t, c, hash, tc.reason == "", tc.reason)
	}

	// A call that names no object runs on every node, so it pays its whole budget.
	hash := submitHostile(t, node0, hostileTx{key: key, pod: cli.SystemPod(), fn: "no_such_function", gasCoin: gas[:], maxGas: params.MaxGas})
	requireVerdictAll(stepCtx(t), t, c, hash, false, "execution_error")
	for _, n := range c.Alive() {
		_, err := n.WaitEvent(stepCtx(t), "fees.deducted", harness.Attr("tx", hex.EncodeToString(hash[:])),
			harness.Attr("amount", params.MaxGas*params.GasPrice), harness.Attr("covered", true))
		requireNoErr(t, err)
	}
}
