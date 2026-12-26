package genesis

import (
	"math/rand/v2"

	"BluePods/internal/types"
)

const (
	// MaxTxLifetime is how many epochs ahead a transaction's last epoch may be set.
	// It is long enough for a sponsor or an offline signer to take their time, and
	// bounds how long every node must remember a processed transaction.
	MaxTxLifetime uint64 = 256

	// defaultTxLifetime is how many epochs ahead a builder sets it when nobody asks
	// for more. A transaction commits within seconds, so this only has to absorb the
	// distance between the epoch the builder sees and the one it commits in.
	defaultTxLifetime uint64 = 10
)

// Terms are what a signed body says beyond the operation itself: who pays for it, how
// long it stands, and what makes it unique.
type Terms struct {
	FeePayer   []byte // FeePayer is the 32-byte sponsor pubkey paying the gas (empty if self-paid)
	ValidUntil uint64 // ValidUntil is the last epoch the transaction may commit in
	Nonce      uint64 // Nonce sets apart two transactions that ask for the same thing
}

// NewTerms returns the terms of a self-paid transaction built during the given epoch.
func NewTerms(epoch uint64) Terms {
	return Terms{ValidUntil: epoch + defaultTxLifetime, Nonce: rand.Uint64()}
}

// ExtractTerms reads the terms a transaction was signed under.
func ExtractTerms(tx *types.Transaction) Terms {
	return Terms{FeePayer: tx.FeePayerBytes(), ValidUntil: tx.ValidUntil(), Nonce: tx.Nonce()}
}
