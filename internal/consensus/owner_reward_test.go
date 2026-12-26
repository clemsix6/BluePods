package consensus

import (
	"encoding/json"
	"fmt"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/state"
)

// ownedNetwork is a network of two founders whose owners are the ones given, with a
// starting coin under each node key and each owner.
func ownedNetwork(t *testing.T, vals []testValidator, owners []genesis.Hex32) *genesis.Network {
	t.Helper()

	file := genesis.Network{Name: "owners", BornAt: 1, EpochLength: genesis.MinEpochLength}
	seen := make(map[genesis.Hex32]bool)

	for i, v := range vals {
		founder, err := genesis.NewFounder(v.privKey, owners[i], fmt.Sprintf("192.0.2.1:%d", 9000+i), genesis.MinValidatorStake)
		if err != nil {
			t.Fatalf("founder: %v", err)
		}
		file.Founders = append(file.Founders, founder)
		file.Coins = append(file.Coins, genesis.Coin{Owner: founder.Key, Amount: 500})

		if !seen[founder.Owner] {
			seen[founder.Owner] = true
			file.Coins = append(file.Coins, genesis.Coin{Owner: founder.Owner, Amount: 100})
		}
	}

	data, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	network, err := genesis.ParseNetwork(data)
	if err != nil {
		t.Fatalf("parse network: %v", err)
	}

	return network
}

// settleFirstEpoch seeds the network, has both founders produce in the first epoch, and
// crosses the boundaries that settle it.
func settleFirstEpoch(t *testing.T, network *genesis.Network, vals []testValidator) *crashNode {
	t.Helper()

	db := newTestStorage(t)
	n := &crashNode{db: db, st: state.New(db, nil)}
	n.dag = New(db, network.Validators(), nil, testSystemPod, 0, vals[0].privKey, nil,
		WithEpochLength(10), WithThermostat(testThermostatParams()), WithListenerMode())
	t.Cleanup(func() { n.dag.Close() })

	params := DefaultFeeParams()
	n.dag.SetFeeSystem(n.st, &params, nil)
	n.dag.SeedGenesis(network.InitialState(), network.ID())

	produced := []Hash{addDagVertex(t, n.dag, vals[0], 5, nil), addDagVertex(t, n.dag, vals[1], 5, nil)}

	n.dag.commitMu.Lock()
	defer n.dag.commitMu.Unlock()

	n.dag.applyBatch(5, produced)
	n.dag.transitionEpoch(10)
	n.dag.transitionEpoch(20)

	return n
}

// balanceOf reads the balance of the starting coin of owner.
func balanceOf(t *testing.T, n *crashNode, owner genesis.Hex32) uint64 {
	t.Helper()

	balance, err := readCoinBalance(n.st.GetObject(genesis.GenesisCoinID(owner)))
	if err != nil {
		t.Fatalf("coin of %x: %v", owner[:4], err)
	}

	return balance
}

// TestRewardsReachTheOwner settles an epoch of two founders, with an owner each and with
// one for both. The liquid rewards reach the owners' coins and never a node key's, and
// sharing a coin neither loses nor creates any of them.
func TestRewardsReachTheOwner(t *testing.T) {
	vals, _ := seededValidatorSet(2)
	first, second := genesis.Hex32{0xA1}, genesis.Hex32{0xA2}

	apartFile := ownedNetwork(t, vals, []genesis.Hex32{first, second})
	apart := settleFirstEpoch(t, apartFile, vals)
	sharedFile := ownedNetwork(t, vals, []genesis.Hex32{first, first})
	shared := settleFirstEpoch(t, sharedFile, vals)

	gainedFirst, gainedSecond := balanceOf(t, apart, first)-100, balanceOf(t, apart, second)-100
	if gainedFirst == 0 || gainedSecond == 0 {
		t.Fatalf("owners gained %d and %d, want both rewarded", gainedFirst, gainedSecond)
	}
	if got := balanceOf(t, shared, first) - 100; got != gainedFirst+gainedSecond {
		t.Errorf("the shared owner gained %d, want both rewards, %d", got, gainedFirst+gainedSecond)
	}

	for name, n := range map[string]*crashNode{"apart": apart, "shared": shared} {
		for _, v := range vals {
			if got := balanceOf(t, n, genesis.Hex32(v.pubKey)); got != 500 {
				t.Errorf("%s: coin of a node key holds %d, want it untouched at 500", name, got)
			}
		}
		n.requireSupplyBalances(t)
	}

	if a, s := apart.st.TotalSupply(), shared.st.TotalSupply(); a-apartFile.InitialState().Supply != s-sharedFile.InitialState().Supply {
		t.Errorf("sharing an owner changed what the epoch minted: supply %d and %d", a, s)
	}
}
