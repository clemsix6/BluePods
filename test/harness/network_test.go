package harness

import (
	"path/filepath"
	"testing"
	"time"

	"BluePods/internal/genesis"
)

// TestWriteNetworkGivesTheFounderAnOwner reads back the file of a cluster: its founder is
// owned by a key apart from its node key, whose coin comes out of the reserve.
func TestWriteNetworkGivesTheFounderAnOwner(t *testing.T) {
	dir := t.TempDir()
	founder := &Node{KeyPath: filepath.Join(dir, "node.key"), QUICAddr: "127.0.0.1:9000"}
	path := filepath.Join(dir, "network.json")

	before := uint64(time.Now().UnixMilli())
	if err := writeNetwork(path, founder, [32]byte{1}, resolveOptions(1, nil)); err != nil {
		t.Fatalf("write network: %v", err)
	}
	network, err := genesis.LoadNetwork(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	if after := uint64(time.Now().UnixMilli()); network.BornAt < before || network.BornAt > after {
		t.Errorf("born_at %d, want the clock of the machine, between %d and %d", network.BornAt, before, after)
	}

	entry := network.Founders[0]
	coins := map[genesis.Hex32]uint64{}
	for _, c := range network.Coins {
		coins[c.Owner] = c.Amount
	}
	if entry.Owner == entry.Key || coins[entry.Owner] == 0 || coins[entry.Key] == 0 {
		t.Errorf("owner %x of key %x, coins %v", entry.Owner[:4], entry.Key[:4], coins)
	}
	if got := network.InitialState().Supply; got != defaultInitialMint {
		t.Errorf("supply %d, want the initial mint %d", got, uint64(defaultInitialMint))
	}
}
