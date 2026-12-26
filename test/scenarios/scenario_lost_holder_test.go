package scenarios

import (
	"bytes"
	"testing"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// lostHolderSize is the validator count for TestScenarioLostHolder: enough for
	// another node to take over when a holder is gone.
	lostHolderSize = 8

	// lostHolderReplication is how many nodes hold the object. It is the fewest whose
	// quorum does without one of them.
	lostHolderReplication = 5

	// lostHolderEpochLength leaves room for a write between two boundaries, and lets the
	// scenario cross several.
	lostHolderEpochLength = 100
)

// heldObject is a replicated object, with what its owner needs to change it.
type heldObject struct {
	id    [32]byte       // id is the object's ID
	owner *client.Wallet // owner is the wallet that controls the object
	gas   [32]byte       // gas is the coin that pays for each change
}

// TestScenarioLostHolder kills one holder of an object for good, without a warning, as when
// a machine dies. The object must stay readable from every node and its owner must still be
// able to change it: at once, then in an epoch that opened with the dead validator in it,
// then once the dead validator's owner withdrew it and another node took its copy over.
func TestScenarioLostHolder(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lostHolderSize, harness.WithEpochLength(lostHolderEpochLength))
	node0, cli := c.Node(0), c.Client(0)

	object := createHeldObject(t, c)
	lost := holderToLose(t, c, object.id)
	c.Kill(lost.Index)

	t.Run("at_once", func(t *testing.T) {
		requireStillUsable(t, c, object, "one holder is dead")
	})

	t.Run("in_an_epoch_opened_without_it", func(t *testing.T) {
		waitNextBoundary(t, node0)
		requireStillUsable(t, c, object, "a boundary passed")
	})

	t.Run("once_another_took_over", func(t *testing.T) {
		owner := walletFromNodeKey(t, lost)
		requireNoErr(t, owner.DeregisterValidator(cli))
		waitRemovedAtBoundary(t, node0, map[string]bool{hexID(owner.Pubkey()): true})

		waitHolders(stepCtx(t), t, c, object.id, lostHolderReplication)
		requireSameCopies(t, c, object.id)
		requireStillUsable(t, c, object, "another node took over")
		requireSameCopies(t, c, object.id)
	})

	requireZeroRollback(t, c)
}

// createHeldObject creates an object and waits for all its holders to store it.
func createHeldObject(t *testing.T, c *harness.Cluster) heldObject {
	t.Helper()

	owner, gas := fundedWallet(stepCtx(t), t, c.Client(0), c.Node(0), 10_000_000)

	id, hash, err := owner.CreateObject(c.Client(0), lostHolderReplication, []byte("all holders alive"), gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	waitHolders(stepCtx(t), t, c, id, lostHolderReplication)

	return heldObject{id: id, owner: owner, gas: gas}
}

// holderToLose returns a holder of the object other than node 0, which serves the client.
func holderToLose(t *testing.T, c *harness.Cluster, id [32]byte) *harness.Node {
	t.Helper()

	holders := holderSet(t, c, id)
	for _, n := range c.Alive() {
		if n.Index != 0 && holders[n.Index] {
			return n
		}
	}

	t.Fatalf("no node but node 0 holds object %x", id[:4])

	return nil
}

// requireStillUsable changes the object's content, then reads the new content through every
// node that is alive, holder or not.
func requireStillUsable(t *testing.T, c *harness.Cluster, object heldObject, content string) {
	t.Helper()

	before, err := c.Client(0).GetObject(object.id)
	requireNoErr(t, err)

	hash, err := object.owner.SetObject(c.Client(0), object.id, []byte(content), object.gas)
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
	waitHolderVersionsPast(stepCtx(t), t, c, object.id, before.Version)

	for _, n := range c.Alive() {
		got, err := c.Client(n.Index).GetObject(object.id)
		if err != nil {
			t.Fatalf("node %d cannot serve the object: %v", n.Index, err)
		}
		if !bytes.HasSuffix(got.Content, []byte(content)) {
			t.Fatalf("node %d serves %q, want %q", n.Index, got.Content, content)
		}
	}
}

// requireSameCopies checks that every copy of the object in the cluster is the same, byte
// for byte, and that there are as many as its replication asks for.
func requireSameCopies(t *testing.T, c *harness.Cluster, id [32]byte) {
	t.Helper()

	var first []byte
	copies := 0

	for _, n := range c.Alive() {
		data, err := client.NewQUICTransport(n.QUICAddr).GetObjectLocal(id)
		requireNoErr(t, err)
		if data == nil {
			continue
		}

		copies++
		if first == nil {
			first = data
		}
		if !bytes.Equal(data, first) {
			t.Fatalf("node %d holds another copy of object %x than the others", n.Index, id[:4])
		}
	}

	if copies != lostHolderReplication {
		t.Fatalf("%d nodes hold object %x, want %d", copies, id[:4], lostHolderReplication)
	}
}
