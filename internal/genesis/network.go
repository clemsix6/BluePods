package genesis

import (
	"errors"
	"fmt"
	"math"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/zeebo/blake3"

	"BluePods/internal/validators"
)

// MinEpochLength is the shortest epoch a network may have. A node knows the
// committees of only the epochs around the one its commit cursor is in, so
// production runs at most one epoch ahead: an epoch shorter than the wait for
// its last round to be decided would leave each waiting for the other. It is
// also the floor for the grace window of the previous epoch's attestations,
// which must not outlast an epoch.
const MinEpochLength uint64 = 50

// maxSupply is the largest total supply a file may hold. Stake computations
// multiply amounts bounded by the supply by per-mille factors, the voting cap
// among them, and each such product must fit in 64 bits.
const maxSupply uint64 = math.MaxUint64 / 1000

// Network is what every node of a network agrees on before the first one starts.
type Network struct {
	Name        string    `json:"name"`         // Name tells networks apart for their operators
	BornAt      uint64    `json:"born_at"`      // BornAt is the planned launch, in milliseconds since the Unix epoch
	SystemPod   Hex32     `json:"system_pod"`   // SystemPod is the hash of the system pod WASM
	EpochLength uint64    `json:"epoch_length"` // EpochLength is the number of rounds per epoch
	MaxChurn    int       `json:"max_churn"`    // MaxChurn limits validator changes per epoch, zero for no limit
	Founders    []Founder `json:"founders"`     // Founders are the validators of the first epoch
	Coins       []Coin    `json:"coins"`        // Coins are the coins that exist at genesis

	id [32]byte // id is the fingerprint of the bytes the network was read from
}

// Coin is one starting coin of a network file.
type Coin struct {
	Owner  Hex32  `json:"owner"`  // Owner is the Ed25519 public key owning the coin
	Amount uint64 `json:"amount"` // Amount is its starting balance
}

// ParseNetwork reads a network file and refuses any that is not exactly formed
// or that describes a network which could not run.
func ParseNetwork(data []byte) (*Network, error) {
	n := &Network{}

	if err := strictUnmarshal(data, n); err != nil {
		return nil, fmt.Errorf("parse network file:\n%w", err)
	}

	if err := n.check(); err != nil {
		return nil, fmt.Errorf("check network file:\n%w", err)
	}

	n.id = blake3.Sum256(data)

	return n, nil
}

// LoadNetwork reads the network file at path.
func LoadNetwork(path string) (*Network, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read network file:\n%w", err)
	}

	return ParseNetwork(data)
}

// ID is the identity of the network: the BLAKE3 hash of the file's exact bytes.
func (n *Network) ID() [32]byte {
	return n.id
}

// Validators returns the founders as a new validator set, which the caller owns.
// Each founder is rewarded on its owner's starting coin.
func (n *Network) Validators() *validators.ValidatorSet {
	set := validators.NewValidatorSet(nil)

	for _, f := range n.Founders {
		key := validators.Hash(f.Key)
		set.AddWithStake(key, f.Address, f.BLSKey, f.Stake, 0, false)
		set.SetRewardCoin(key, GenesisCoinID(f.Owner))
	}

	return set
}

// check applies every rule a network file must hold beyond its shape.
func (n *Network) check() error {
	if n.Name == "" || strings.ContainsRune(n.Name, utf8.RuneError) {
		return errors.New("name is empty or unreadable")
	}

	if n.BornAt == 0 {
		return errors.New("born_at is missing or zero: a network states when it is born")
	}

	if n.EpochLength < MinEpochLength {
		return fmt.Errorf("epoch length %d is below the minimum %d", n.EpochLength, MinEpochLength)
	}

	if n.MaxChurn < 0 {
		return fmt.Errorf("max churn %d is negative", n.MaxChurn)
	}

	coinOwners, err := n.checkCoins()
	if err != nil {
		return err
	}

	if err := n.checkFounders(coinOwners); err != nil {
		return err
	}

	return n.checkSupply()
}

// checkCoins refuses a repeated owner and returns the set of owners.
func (n *Network) checkCoins() (map[Hex32]bool, error) {
	owners := make(map[Hex32]bool, len(n.Coins))

	for i, c := range n.Coins {
		if owners[c.Owner] {
			return nil, fmt.Errorf("coin %d: owner %x is present twice", i, c.Owner)
		}
		owners[c.Owner] = true
	}

	return owners, nil
}

// checkFounders refuses a founder that is invalid, repeated, or whose owner has no
// starting coin to receive its rewards. Founders may share an owner.
func (n *Network) checkFounders(coinOwners map[Hex32]bool) error {
	if len(n.Founders) == 0 {
		return errors.New("no founder")
	}

	keys := make(map[Hex32]bool, len(n.Founders))
	blsKeys := make(map[Hex48]bool, len(n.Founders))

	for i, f := range n.Founders {
		if err := f.check(); err != nil {
			return fmt.Errorf("founder %d:\n%w", i, err)
		}

		if keys[f.Key] || blsKeys[f.BLSKey] {
			return fmt.Errorf("founder %d: key or BLS key is present twice", i)
		}
		keys[f.Key], blsKeys[f.BLSKey] = true, true

		if !coinOwners[f.Owner] {
			return fmt.Errorf("founder %d: owner key %x has no starting coin", i, f.Owner)
		}
	}

	return nil
}

// checkSupply bounds the sum of the stakes and of the coins, without ever
// computing a sum past the bound.
func (n *Network) checkSupply() error {
	amounts := make([]uint64, 0, len(n.Founders)+len(n.Coins))

	for _, f := range n.Founders {
		amounts = append(amounts, f.Stake)
	}

	for _, c := range n.Coins {
		amounts = append(amounts, c.Amount)
	}

	var supply uint64

	for _, amount := range amounts {
		if amount > maxSupply-supply {
			return fmt.Errorf("total supply exceeds %d", maxSupply)
		}
		supply += amount
	}

	return nil
}
