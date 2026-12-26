//go:build !js

package client

import (
	"fmt"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
)

// RegisterValidator (re-)registers this wallet's key as a validator, optionally
// designating a reward coin (zero value = no designation). Raw, gas-free tx. The
// registration claims the BLS key derived from the wallet's own, the only one the
// wallet can prove possession of, so a wallet whose signer keeps its secret cannot
// register.
func (w *Wallet) RegisterValidator(c *Client, quicAddr string, rewardCoin [32]byte) error {
	terms, err := c.newTerms()
	if err != nil {
		return err
	}

	txBytes, err := w.buildRegisterValidatorTx(terms, c.systemPod, quicAddr, rewardCoin)
	if err != nil {
		return fmt.Errorf("build register_validator tx:\n%w", err)
	}

	if err := c.submit(txBytes); err != nil {
		return fmt.Errorf("submit register_validator tx:\n%w", err)
	}

	return nil
}

// buildRegisterValidatorTx builds this wallet's signed register_validator
// transaction, optionally designating a reward coin.
func (w *Wallet) buildRegisterValidatorTx(terms genesis.Terms, pod [32]byte, quicAddr string, rewardCoin [32]byte) ([]byte, error) {
	secret, err := w.secret()
	if err != nil {
		return nil, err
	}

	key, err := attest.DeriveFromED25519(secret)
	if err != nil {
		return nil, fmt.Errorf("derive BLS key:\n%w", err)
	}

	return genesis.BuildRegisterValidatorRawTx(secret, pod, quicAddr,
		key.PublicKeyBytes(), key.ProveKeyPossession(w.Pubkey()), rewardCoin, terms), nil
}
