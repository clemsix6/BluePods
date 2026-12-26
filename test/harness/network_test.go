package harness

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"BluePods/internal/genesis"
)

// founderNodes returns n nodes that only have what the network file reads and writes.
func founderNodes(t *testing.T, n int) []*Node {
	t.Helper()

	nodes := make([]*Node, n)
	for i := range nodes {
		nodes[i] = &Node{
			Index:    i,
			KeyPath:  filepath.Join(t.TempDir(), "node.key"),
			QUICAddr: fmt.Sprintf("127.0.0.1:%d", 9000+i),
		}
	}

	return nodes
}

// writeAndLoad writes the network file of founders and reads it back as a node does.
func writeAndLoad(t *testing.T, founders []*Node, o clusterOpts) *genesis.Network {
	t.Helper()

	path := filepath.Join(t.TempDir(), "network.json")
	if err := writeNetwork(path, founders, [32]byte{1}, o); err != nil {
		t.Fatalf("write network: %v", err)
	}

	network, err := genesis.LoadNetwork(path)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	return network
}

// TestWriteNetworkSharesTheStake reads back the files of clusters of several sizes: every
// node is a founder, all of them hold the same stake, and the supply never moves.
func TestWriteNetworkSharesTheStake(t *testing.T) {
	for _, size := range []int{1, 2, 3, 12} {
		nodes := founderNodes(t, size)
		network := writeAndLoad(t, nodes, resolveOptions(nil))

		if len(network.Founders) != size {
			t.Fatalf("%d founders, want %d", len(network.Founders), size)
		}
		for i, f := range network.Founders {
			key, err := nodePubkey(nodes[i])
			if err != nil {
				t.Fatalf("read key: %v", err)
			}
			if f.Key != genesis.Hex32(key) || f.Address != nodes[i].QUICAddr {
				t.Errorf("founder %d of %d: entry %x at %s is not node %d", i, size, f.Key[:4], f.Address, i)
			}
			if want := networkSupply / stakedShare / uint64(size); f.Stake != want {
				t.Errorf("founder %d of %d has %d at stake, want %d", i, size, f.Stake, want)
			}
		}
		if got := network.InitialState().Supply; got != networkSupply {
			t.Errorf("%d founders: supply %d, want %d", size, got, networkSupply)
		}
	}
}

// TestWriteNetworkGivesEveryFounderItsCoins reads back the file of a cluster: every
// founder is owned by a key apart from its node key, both keys have a coin, and only the
// first node key holds more than a small one.
func TestWriteNetworkGivesEveryFounderItsCoins(t *testing.T) {
	const size = 4
	network := writeAndLoad(t, founderNodes(t, size), resolveOptions(nil))

	coins := map[genesis.Hex32]uint64{}
	for _, c := range network.Coins {
		coins[c.Owner] = c.Amount
	}

	reserve := networkSupply - networkSupply/stakedShare - (2*size-1)*smallCoin
	for i, f := range network.Founders {
		want := smallCoin
		if i == 0 {
			want = reserve
		}
		if f.Owner == f.Key || coins[f.Owner] != smallCoin || coins[f.Key] != want {
			t.Errorf("founder %d: owner %x holds %d, key %x holds %d, want %d and %d",
				i, f.Owner[:4], coins[f.Owner], f.Key[:4], coins[f.Key], smallCoin, want)
		}
	}
}

// TestWriteNetworkTellsItsBirthAndSettings reads back what the file says beside its
// founders: the clock of the machine, and the options of the cluster.
func TestWriteNetworkTellsItsBirthAndSettings(t *testing.T) {
	o := resolveOptions([]Option{WithEpochLength(70), WithMaxChurn(3)})

	before := uint64(time.Now().UnixMilli())
	network := writeAndLoad(t, founderNodes(t, 1), o)

	if after := uint64(time.Now().UnixMilli()); network.BornAt < before || network.BornAt > after {
		t.Errorf("born_at %d, want the clock of the machine, between %d and %d", network.BornAt, before, after)
	}
	if network.EpochLength != 70 || network.MaxChurn != 3 {
		t.Errorf("epoch length %d and max churn %d, want 70 and 3", network.EpochLength, network.MaxChurn)
	}
}

// TestWriteNetworkRefusesASettingTheFileDoesNotAllow has the test that asked for too
// short an epoch told so, before any node starts.
func TestWriteNetworkRefusesASettingTheFileDoesNotAllow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "network.json")
	o := resolveOptions([]Option{WithEpochLength(genesis.MinEpochLength - 1)})

	if err := writeNetwork(path, founderNodes(t, 1), [32]byte{1}, o); err == nil {
		t.Fatal("an epoch below the minimum was accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the refused file was written: %v", err)
	}
}
