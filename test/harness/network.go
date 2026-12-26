package harness

import (
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"BluePods/internal/genesis"
)

// defaultEpochLength is the rounds per epoch of a cluster that asks for nothing: long
// enough that a scenario which is not about epochs crosses none, or few.
const defaultEpochLength = 1000

const (
	// networkSupply is the whole supply of a cluster's network, stakes and coins
	// together, whatever the number of founders.
	networkSupply uint64 = 1_000_000_000_000

	// stakedShare is how much of the supply the founders have at stake: one part in this
	// many, which they share equally.
	stakedShare = 2

	// smallCoin is a starting coin that only has to exist, on an owner key for the
	// rewards to land on, or to pay fees, on a node key.
	smallCoin uint64 = 1_000_000
)

// writeNetwork gives every founder its key and writes at path the network file that
// names them all, with equal stakes. Each founder has two starting coins: one on its node
// key, and one on an owner key of its own, which its stake and rewards belong to. What
// the supply has left is the reserve the faucet draws from, on the node key of the first.
func writeNetwork(path string, founders []*Node, systemPod [32]byte, o clusterOpts) error {
	network := genesis.Network{
		Name:        "harness",
		BornAt:      uint64(time.Now().UnixMilli()),
		SystemPod:   systemPod,
		EpochLength: o.epochLength,
		MaxChurn:    o.maxChurn,
	}

	stake := networkSupply / stakedShare / uint64(len(founders))
	reserve := networkSupply

	for _, n := range founders {
		entry, err := newFounderEntry(n, stake)
		if err != nil {
			return fmt.Errorf("founder %d:\n%w", n.Index, err)
		}

		network.Founders = append(network.Founders, entry)
		network.Coins = append(network.Coins,
			genesis.Coin{Owner: entry.Key, Amount: smallCoin},
			genesis.Coin{Owner: entry.Owner, Amount: smallCoin})
		reserve -= stake + 2*smallCoin
	}
	network.Coins[0].Amount += reserve

	return saveNetwork(path, network)
}

// saveNetwork writes the network file at path. A setting the format does not allow is
// refused here, so that the test that asked for it is told, and not the log of a node that
// would not start.
func saveNetwork(path string, network genesis.Network) error {
	data, err := json.Marshal(network)
	if err != nil {
		return fmt.Errorf("encode network file:\n%w", err)
	}

	if _, err := genesis.ParseNetwork(data); err != nil {
		return fmt.Errorf("network file of the cluster:\n%w", err)
	}

	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write network file:\n%w", err)
	}

	return nil
}

// newFounderEntry writes the node key of founder and returns its entry, owned by a key
// of its own. The node key comes first because the file names it, before the node has
// ever run.
func newFounderEntry(founder *Node, stake uint64) (genesis.Founder, error) {
	var none genesis.Founder

	_, key, err := ed25519.GenerateKey(nil)
	if err != nil {
		return none, fmt.Errorf("generate founder key:\n%w", err)
	}
	if err := os.WriteFile(founder.KeyPath, key, 0o600); err != nil {
		return none, fmt.Errorf("write founder key:\n%w", err)
	}

	owner, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		return none, fmt.Errorf("generate owner key:\n%w", err)
	}

	entry, err := genesis.NewFounder(key, genesis.Hex32(owner), founder.QUICAddr, stake)
	if err != nil {
		return none, fmt.Errorf("founder entry:\n%w", err)
	}

	return entry, nil
}
