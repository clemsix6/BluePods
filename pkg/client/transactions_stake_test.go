package client

import (
	"encoding/binary"
	"testing"

	"BluePods/internal/types"
)

// TestBondTxUsesCoinAsMutableRefAndGas verifies that a bond built through
// buildCoinTx (what Wallet.Bond calls) carries the "bond" function name, the
// Borsh-encoded amount, and uses the staked coin as both its first mutable_ref
// and its gas coin.
func TestBondTxUsesCoinAsMutableRefAndGas(t *testing.T) {
	var coinID [32]byte
	coinID[0] = 0x44
	w := newGasTestWallet(coinID)

	const amount = 5000

	txBytes, _ := mustBuild(t)(w.buildCoinTx(testTerms, testPod(), "bond", encodeStakeArgs(amount), nil, coinID, 3))

	tx := types.GetRootAsTransaction(txBytes, 0)

	if string(tx.FunctionName()) != "bond" {
		t.Errorf("func name: got %q, want %q", tx.FunctionName(), "bond")
	}

	if got := binary.LittleEndian.Uint64(tx.ArgsBytes()); got != amount {
		t.Errorf("amount: got %d, want %d", got, uint64(amount))
	}

	if tx.MutableRefsLength() != 1 {
		t.Fatalf("mutable refs: got %d, want 1", tx.MutableRefsLength())
	}

	var ref types.ObjectRef
	tx.MutableRefs(&ref, 0)

	var gotID [32]byte
	copy(gotID[:], ref.IdBytes())
	if gotID != coinID {
		t.Errorf("mutable ref id mismatch: got %x, want %x", gotID[:8], coinID[:8])
	}

	assertGasCoinTx(t, txBytes, coinID)
}
