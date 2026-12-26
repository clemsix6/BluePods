//go:build !js

package client

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// TestRegisterValidatorTxCarriesRewardCoinAndNoGas verifies that
// Wallet.buildRegisterValidatorTx (what RegisterValidator submits) builds a
// register_validator transaction carrying the designated reward coin, with no
// gas coin (it is a raw, gas-free transaction).
func TestRegisterValidatorTxCarriesRewardCoinAndNoGas(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	w := NewWalletFromKey(priv)

	var rewardCoin [32]byte
	rewardCoin[0] = 0x55

	txBytes, err := w.buildRegisterValidatorTx(testTerms, testPod(), "127.0.0.1:9000", rewardCoin)
	if err != nil {
		t.Fatalf("build register_validator tx: %v", err)
	}

	tx := types.GetRootAsTransaction(txBytes, 0)

	if string(tx.FunctionName()) != "register_validator" {
		t.Errorf("func name: got %q, want %q", tx.FunctionName(), "register_validator")
	}

	if len(tx.GasCoinBytes()) != 0 {
		t.Errorf("gas coin: got %x, want none (raw gas-free tx)", tx.GasCoinBytes())
	}

	got, ok := genesis.DecodeRegisterValidatorRewardCoin(tx.ArgsBytes())
	if !ok {
		t.Fatal("reward coin not present in args")
	}
	if got != rewardCoin {
		t.Errorf("reward coin: got %x, want %x", got[:8], rewardCoin[:8])
	}
}

// TestRegisterValidatorTxWithoutRewardCoin verifies a zero reward coin encodes
// as "no designation", matching genesis.DecodeRegisterValidatorRewardCoin's
// ok=false absence case.
func TestRegisterValidatorTxWithoutRewardCoin(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	w := NewWalletFromKey(priv)

	txBytes, err := w.buildRegisterValidatorTx(testTerms, testPod(), "127.0.0.1:9000", [32]byte{})
	if err != nil {
		t.Fatalf("build register_validator tx: %v", err)
	}

	tx := types.GetRootAsTransaction(txBytes, 0)

	if _, ok := genesis.DecodeRegisterValidatorRewardCoin(tx.ArgsBytes()); ok {
		t.Error("expected no reward coin designation for a zero rewardCoin")
	}
}

// TestRegisterValidatorTxProvesBLSKeyPossession verifies that the registration a
// wallet submits carries a proof of possession of the BLS key it claims, bound to
// the wallet's own Ed25519 identity. Without it the commit path refuses the
// registration, because an unproven key can be chosen to forge an aggregate
// attestation on its own.
func TestRegisterValidatorTxProvesBLSKeyPossession(t *testing.T) {
	w := newRegisteringTestWallet(t)
	blsPubkey := walletBLSKey(t, w)

	txBytes, err := w.buildRegisterValidatorTx(testTerms, testPod(), "127.0.0.1:9000", [32]byte{})
	if err != nil {
		t.Fatalf("build register_validator tx: %v", err)
	}

	tx := types.GetRootAsTransaction(txBytes, 0)
	_, gotKey, gotPoP, _ := genesis.DecodeRegisterValidatorArgs(tx.ArgsBytes())

	if string(gotKey) != string(blsPubkey) {
		t.Fatalf("claimed key = %x, want %x", gotKey, blsPubkey)
	}

	if !attest.VerifyKeyPossession(gotPoP, w.Pubkey(), gotKey) {
		t.Error("the registration must carry a valid proof of possession of the claimed key")
	}
}

// newRegisteringTestWallet builds a wallet on a fresh Ed25519 key, the identity a
// registration's proof of possession is bound to.
func newRegisteringTestWallet(t *testing.T) *Wallet {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return NewWalletFromKey(priv)
}

// walletBLSKey returns the BLS public key the wallet's Ed25519 key derives, the
// only key it can prove possession of.
func walletBLSKey(t *testing.T, w *Wallet) []byte {
	t.Helper()

	secret, err := w.secret()
	if err != nil {
		t.Fatalf("secret: %v", err)
	}

	key, err := attest.DeriveFromED25519(secret)
	if err != nil {
		t.Fatalf("derive BLS key: %v", err)
	}

	return key.PublicKeyBytes()
}

// TestSigner_WithoutItsSecretDoesNotRegister checks a wallet whose signer keeps the private
// key says it cannot register, since the BLS key derives from it, and sends nothing.
func TestSigner_WithoutItsSecretDoesNotRegister(t *testing.T) {
	node := signerNode()
	w := walletOf(newScriptedSigner(nil))

	if err := w.RegisterValidator(clientOf(node), "127.0.0.1:9000", [32]byte{}); !errors.Is(err, errNoSecret) {
		t.Errorf("register: error = %v, want %v", err, errNoSecret)
	}

	if len(node.submitted) != 0 {
		t.Errorf("%d transactions sent", len(node.submitted))
	}
}
