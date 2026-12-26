package scenarios

import (
	"testing"
	"time"

	"BluePods/internal/attest"
	"BluePods/internal/validators"
	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// silentHolders is how many holders stop answering: few enough for most copies of the
	// object to stay within reach.
	silentHolders = 2

	// silentHoldersObjects bounds the search for an object whose first holders can all be
	// lost, node 0 being none of them.
	silentHoldersObjects = 20
)

// TestScenarioSilentHolders kills the two best ranked holders of an object, without a
// warning. Three of its five copies are left, so a node that holds none must still serve it,
// and in time for the client.
func TestScenarioSilentHolders(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lostHolderSize)
	id, ranked := objectToSilence(t, c)
	reader := ranked[lostHolderReplication]

	for _, n := range ranked[:silentHolders] {
		c.Kill(n.Index)
	}

	requireServedThroughout(t, reader, id)
}

// objectToSilence creates objects until node 0 is none of the first holders of one. It
// returns that object, and all the nodes in the order in which they rank for it.
func objectToSilence(t *testing.T, c *harness.Cluster) ([32]byte, []*harness.Node) {
	t.Helper()

	for range silentHoldersObjects {
		id := createHeldObject(t, c).id
		ranked := rankedNodes(t, c, id)

		first := false
		for _, n := range ranked[:silentHolders] {
			first = first || n.Index == 0
		}
		if !first && ranked[lostHolderReplication].Index != 0 {
			return id, ranked
		}
	}

	t.Fatalf("node 0 is a first holder of all %d objects", silentHoldersObjects)

	return [32]byte{}, nil
}

// rankedNodes returns every node in the order in which holders are picked for the object.
func rankedNodes(t *testing.T, c *harness.Cluster, id [32]byte) []*harness.Node {
	t.Helper()

	byKey := make(map[validators.Hash]*harness.Node)
	var keys []validators.Hash

	for _, n := range c.Nodes() {
		key := validators.Hash(walletFromNodeKey(t, n).Pubkey())
		byKey[key] = n
		keys = append(keys, key)
	}

	var ranked []*harness.Node
	for _, key := range attest.ComputeHolders(validators.NewValidatorSet(keys), id, len(keys)) {
		ranked = append(ranked, byKey[key])
	}

	return ranked
}

// requireServedThroughout reads the object through one node for as long as a dead peer can
// go unnoticed, and fails on each read it does not serve.
func requireServedThroughout(t *testing.T, reader *harness.Node, id [32]byte) {
	t.Helper()

	const unnoticed = 45 * time.Second

	start := time.Now()
	for time.Since(start) < unnoticed {
		asked := time.Now()
		data, err := client.NewQUICTransport(reader.QUICAddr).GetObject(id)
		at, took := asked.Sub(start).Round(time.Second), time.Since(asked).Round(time.Millisecond)

		if err != nil || data == nil {
			t.Errorf("%v after the deaths, node %d did not serve the object in %v: found %v, error %v",
				at, reader.Index, took, data != nil, err)
		} else {
			t.Logf("%v after the deaths, served in %v", at, took)
		}

		time.Sleep(time.Second)
	}
}
