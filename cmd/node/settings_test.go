package main

import (
	"fmt"
	"reflect"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
)

// engineSettings reads back from a built engine what decides consensus. The engine
// keeps these to itself, and a getter for each would exist for this test alone.
func engineSettings(dag *consensus.DAG) string {
	engine := reflect.ValueOf(dag).Elem()

	settings := ""
	for _, name := range []string{
		"epochLength", "maxChurnPerEpoch", "minValidators", "isBootstrap", "minStake", "votingCapMille", "commissionBPS", "thermostat",
	} {
		settings += fmt.Sprintf("%s=%v ", name, engine.FieldByName(name))
	}

	return settings + fmt.Sprintf("fees=%v", engine.FieldByName("feeParams").Elem())
}

// listens reports whether an engine was built in listener mode.
func listens(dag *consensus.DAG) bool {
	return reflect.ValueOf(dag).Elem().FieldByName("listenerMode").Bool()
}

// TestEveryPathHoldsTheSameSettings builds the engine by each way of starting, from a
// file whose settings are none of the defaults, and reads them back from the engine. A
// way that lost one would freeze other committees, or charge other fees, than the rest
// of the network.
func TestEveryPathHoldsTheSameSettings(t *testing.T) {
	const epochLength, maxChurn = 77, 3

	key := testNodeKey(t)
	file := fileNetwork(t, genesis.Network{
		EpochLength: epochLength, MaxChurn: maxChurn,
		Founders: []genesis.Founder{founderEntry(t, key, genesis.MinValidatorStake)},
	})
	want := fmt.Sprintf("epochLength=%d maxChurnPerEpoch=%d minValidators=0 isBootstrap=false minStake=0 votingCapMille=100 commissionBPS=1000 thermostat={0 0 0 0 0 0 0} fees=%v",
		epochLength, maxChurn, consensus.DefaultFeeParams())

	for _, listener := range []bool{false, true} {
		dir := t.TempDir()

		for _, path := range []struct {
			name  string
			dir   string
			build func(n *Node) error
		}{
			{"start", dir, (*Node).foundConsensus},
			{"resume", dir, (*Node).resumeConsensus},
			{"sync", t.TempDir(), func(n *Node) error { return n.initSyncedConsensus(&snapshotResult{}) }},
		} {
			t.Run(fmt.Sprintf("%s listener=%v", path.name, listener), func(t *testing.T) {
				n, free := newFetchTestNodeAt(t, path.dir, key)
				defer free()
				n.cfg.Network, n.cfg.Listener = file, listener
				if err := path.build(n); err != nil {
					t.Fatalf("build: %v", err)
				}
				defer n.dag.Close()

				if got := engineSettings(n.dag); got != want {
					t.Errorf("engine built with\n%s\nwant\n%s", got, want)
				}
				if got := listens(n.dag); got != listener {
					t.Errorf("listener mode %v, want %v", got, listener)
				}
			})
		}
	}
}
