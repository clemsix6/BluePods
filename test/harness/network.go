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

// founderShare is how much of the initial mint a founder has bonded: one part in this
// many. The rest is its starting coin.
const founderShare = 10

// ownerCoin is the starting coin of the founder's owner key, taken out of the reserve.
// It is what the founder's rewards land on.
const ownerCoin = 1_000_000

// writeNetwork gives founder its key and writes at path the network file it starts from,
// with that node for only founder. The reserve is the coin of its node key, which the
// faucet draws from, and its stake belongs to an owner key of its own.
func writeNetwork(path string, founder *Node, systemPod [32]byte, o clusterOpts) error {
	stake := o.initialMint / founderShare
	entry, err := newFounderEntry(founder, stake)
	if err != nil {
		return err
	}

	data, err := json.Marshal(genesis.Network{
		Name:        "harness",
		BornAt:      uint64(time.Now().UnixMilli()),
		SystemPod:   systemPod,
		EpochLength: o.epochLength,
		MaxChurn:    o.maxChurn,
		Founders:    []genesis.Founder{entry},
		Coins: []genesis.Coin{
			{Owner: entry.Key, Amount: o.initialMint - stake - ownerCoin},
			{Owner: entry.Owner, Amount: ownerCoin},
		},
	})
	if err != nil {
		return fmt.Errorf("encode network file:\n%w", err)
	}

	// Refused here, a setting the format does not allow is told to the test that asked for
	// it, and not left in the log of a node that would not start.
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
