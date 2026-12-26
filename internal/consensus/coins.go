package consensus

import (
	"fmt"

	"BluePods/internal/state"
	"BluePods/internal/types"
)

// CoinStore provides protocol-level access to coin objects and the supply counter.
// Used for implicit fee deduction and aggregator credits without going through pod execution.
type CoinStore interface {
	// GetObject retrieves a serialized object by ID, or nil if not found.
	GetObject(id [32]byte) []byte
	// SetObject stores a serialized object.
	SetObject(data []byte)
	// DeleteObject removes an object by ID (used to destroy a delegation position
	// on undelegate, a protocol mutation outside pod execution).
	DeleteObject(id [32]byte)
	// TotalSupply returns the protocol-maintained total token supply.
	TotalSupply() uint64
	// SetTotalSupply overwrites the total supply (genesis seeding, snapshot restore).
	SetTotalSupply(supply uint64)
	// AddSupply increases the total supply (protocol issuance).
	AddSupply(amount uint64)
	// SubSupply decreases the total supply (deletion burn, future slashing).
	SubSupply(amount uint64)

	// CoinsTotal returns the protocol-maintained sum of every coin's balance,
	// updated at every protocol coin flow. state.CountCoins recomputes the same sum
	// from the coins themselves.
	CoinsTotal() uint64
	// SetCoinsTotal overwrites coins_total (genesis seeding, snapshot restore).
	SetCoinsTotal(total uint64)
	// AddCoins increases coins_total (a credit into a coin: unbond, undelegate,
	// rewards, remainder, refunds).
	AddCoins(amount uint64)
	// SubCoins decreases coins_total (a debit out of a coin: fees/deposits, bond,
	// delegate).
	SubCoins(amount uint64)
}

// DelegationEnumerator returns the delegation positions targeting a validator.
// It is a narrow read-only contract so consensus never needs general object
// iteration on CoinStore; *state.State implements it (the consensus test stub
// implements it too, so unit tests inject a mock rather than a *state.State).
// The entry type lives in state, the package that owns object storage, so
// consensus can name the result without state importing consensus (a cycle).
type DelegationEnumerator interface {
	// DelegationsFor returns every delegation position targeting validator.
	DelegationsFor(validator [32]byte) []state.DelegationEntry
}

// readCoinBalance reads the balance of a serialized coin. It is what every debit,
// credit and gas check goes through, so none of them touches an object that is not
// a coin.
func readCoinBalance(data []byte) (uint64, error) {
	return types.CoinBalance(types.GetRootAsObject(data, 0))
}

// readCoinOwner extracts the owner pubkey from a serialized Coin object.
func readCoinOwner(data []byte) ([32]byte, error) {
	obj := types.GetRootAsObject(data, 0)

	ownerBytes := obj.OwnerBytes()
	if len(ownerBytes) != 32 {
		return [32]byte{}, fmt.Errorf("invalid owner length: %d", len(ownerBytes))
	}

	var owner [32]byte
	copy(owner[:], ownerBytes)

	return owner, nil
}

// writeCoinBalance returns a copy of a coin holding newBalance. The version is
// left alone: a protocol debit or credit is not a mutation by the owner.
func writeCoinBalance(data []byte, newBalance uint64) []byte {
	coin := types.GetRootAsObject(data, 0).UnPack()
	coin.Content = types.CoinContent(newBalance)

	return coin.Encode()
}

// writeObjectOwner returns a copy of an object under a new parent, stamped with
// the version the tracker already advanced to. The body's owner bytes then equal
// the tracker's parent, and the copy GetObject serves never falls behind the
// version a follow-up mutation is checked against.
func writeObjectOwner(data []byte, newOwner Hash, newParentKind byte, newVersion uint64) []byte {
	obj := types.GetRootAsObject(data, 0).UnPack()
	obj.Owner, obj.ParentKind, obj.Version = newOwner[:], newParentKind, newVersion

	return obj.Encode()
}

// deductCoinFee reads a coin, deducts the fee, and writes back.
// Returns the actual amount deducted and whether the full fee was covered.
// If balance < fee, the entire balance is taken and fullyCovered = false.
func deductCoinFee(store CoinStore, coinID [32]byte, fee uint64) (deducted uint64, fullyCovered bool, err error) {
	data := store.GetObject(coinID)
	if data == nil {
		return 0, false, fmt.Errorf("gas coin not found: %x", coinID[:8])
	}

	balance, err := readCoinBalance(data)
	if err != nil {
		return 0, false, fmt.Errorf("read gas coin balance:\n%w", err)
	}

	if balance >= fee {
		newData := writeCoinBalance(data, balance-fee)
		store.SetObject(newData)
		store.SubCoins(fee)

		return fee, true, nil
	}

	// Insufficient: take remaining balance. It still left the coin, so coins_total
	// falls by exactly what was taken, matching the pooled amount (Task 3).
	newData := writeCoinBalance(data, 0)
	store.SetObject(newData)
	store.SubCoins(balance)

	return balance, false, nil
}

// creditCoin adds amount to a coin's balance.
// Used for aggregator credits. Version is NOT incremented.
func creditCoin(store CoinStore, coinID [32]byte, amount uint64) error {
	if amount == 0 {
		return nil
	}

	data := store.GetObject(coinID)
	if data == nil {
		return fmt.Errorf("credit coin not found: %x", coinID[:8])
	}

	balance, err := readCoinBalance(data)
	if err != nil {
		return fmt.Errorf("read coin balance:\n%w", err)
	}

	// Overflow check: balance + amount must not wrap
	newBalance := balance + amount
	if newBalance < balance {
		return fmt.Errorf("credit overflow: balance=%d + amount=%d wraps", balance, amount)
	}

	newData := writeCoinBalance(data, newBalance)
	store.SetObject(newData)
	store.AddCoins(amount)

	return nil
}
