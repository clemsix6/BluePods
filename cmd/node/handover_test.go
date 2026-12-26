package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	gosync "sync"
	"testing"
	"time"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
)

const (
	// movedVersion is the committed version of the object that changes hands.
	movedVersion = 5

	// movedReplication is how many nodes hold it.
	movedReplication = 2
)

var (
	trueOwner = [32]byte{2} // trueOwner owns the object in every good copy
	oldOwner  = [32]byte{3} // oldOwner owns it in the copies that are not
)

// handover is a network, over real QUIC, one epoch after its first: one node held every
// object, and many validators now share them.
type handover struct {
	before *Node    // before is the only holder of the first epoch
	after  []*Node  // after are the nodes that hold object in the epoch that follows
	object [32]byte // object has all its holders new, and before is not even ranked near them
}

// secondEpoch is the state every handover starts from. A network needs a whole epoch to get
// there, so the tests share it.
var secondEpoch struct {
	once       gosync.Once
	keys       [3]ed25519.PrivateKey   // keys are those of before, then of the after nodes
	validators *consensus.ValidatorSet // validators hold the objects: the three, and many that do not run
	regime     []byte                  // regime is the epoch state each node takes over
}

// newHandover starts the three nodes, none of which has object. Their consensus is
// stopped, so rounds never commit unless a test says so.
func newHandover(t *testing.T) *handover {
	t.Helper()

	secondEpoch.once.Do(func() { runFirstEpoch(t) })
	if secondEpoch.regime == nil {
		t.Fatal("no second epoch: the first test that needed it says why")
	}

	var nodes []*Node
	for _, key := range secondEpoch.keys {
		n, stop := newFetchTestNodeAt(t, t.TempDir(), key)
		t.Cleanup(stop)
		joinSecondEpoch(t, n)

		for _, other := range nodes {
			if _, err := n.network.Connect(other.network.Addr()); err != nil {
				t.Fatalf("connect: %v", err)
			}
		}
		nodes = append(nodes, n)
	}

	h := &handover{before: nodes[0], after: nodes[1:]}
	h.object = h.objects(t, 1)[0]
	h.track(h.object, movedVersion)

	return h
}

// joinSecondEpoch gives a node the consensus state of the second epoch and starts its
// network, with its real handlers.
func joinSecondEpoch(t *testing.T, n *Node) {
	t.Helper()

	n.dag = consensus.New(n.storage, secondEpoch.validators, nil, n.systemPod, 0, n.cfg.PrivateKey, n.state,
		consensus.WithSyncedRegimeState(secondEpoch.regime), consensus.WithDeferredStart())
	n.isHolder = n.buildIsHolder(n.myPubkey())
	n.setupRequestHandlers()

	if err := n.network.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}
}

// runFirstEpoch runs a network of one validator until its first epoch ends, by when many
// others have registered, and fills secondEpoch.
func runFirstEpoch(t *testing.T) {
	t.Helper()

	for i := range secondEpoch.keys {
		_, secondEpoch.keys[i], _ = ed25519.GenerateKey(rand.Reader)
	}
	n, stop := newFetchTestNodeAt(t, t.TempDir(), secondEpoch.keys[0])
	defer stop()

	registrations := [][]byte{registration(t, n, secondEpoch.keys[1]), registration(t, n, secondEpoch.keys[2])}
	for range 2 * objectFetchProbeHolders {
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		registrations = append(registrations, registration(t, n, key))
	}

	// The node commits one of them a round, so all of them do before the epoch ends. None
	// of the others runs, so its rounds must not start to wait for them.
	n.cfg.Bootstrap, n.cfg.MinValidators, n.cfg.EpochLength = true, 1, uint64(len(registrations)+4)
	n.cfg.TransitionGrace = 2 * int(n.cfg.EpochLength)
	if err := n.initConsensus(); err != nil {
		t.Fatalf("start consensus: %v", err)
	}
	for _, tx := range registrations {
		n.dag.SubmitTx(tx)
	}

	awaitNode(t, "the epoch changes", func() bool { return n.dag.Epoch() > 0 })
	n.dag.Close()
	if n.endScan == nil {
		t.Error("the epoch change started no search")
	}
	n.stopObjectScan()
	n.scans.Wait()

	if epoch, holders := n.dag.Epoch(), n.dag.EpochHolders().Len(); epoch != 1 || holders != len(registrations)+1 {
		t.Fatalf("epoch %d with %d validators, want epoch 1 with %d", epoch, holders, len(registrations)+1)
	}
	secondEpoch.validators = n.dag.EpochHolders()
	_, secondEpoch.regime = n.dag.ExportRegimeState()
}

// registration returns the transaction that registers the validator with the given key.
func registration(t *testing.T, n *Node, key ed25519.PrivateKey) []byte {
	t.Helper()

	bls, err := aggregation.DeriveFromED25519(key)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	pub := [32]byte(key.Public().(ed25519.PublicKey))

	return genesis.WrapInATX(genesis.BuildRegisterValidatorRawTx(
		key, n.systemPod, "127.0.0.1:1", bls.PublicKeyBytes(), bls.ProveKeyPossession(pub), [32]byte{}, genesis.NewTerms(0),
	))
}

// awaitNode waits for a condition of a running node.
func awaitNode(t *testing.T, what string, met func() bool) {
	t.Helper()

	for deadline := time.Now().Add(30 * time.Second); !met(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// objects returns that many objects held by the two new nodes alone, and that before is not
// asked for as one of their holders.
func (h *handover) objects(t *testing.T, count int) []consensus.Hash {
	t.Helper()

	n := h.after[0]
	var found []consensus.Hash

	for i := 0; len(found) < count; i++ {
		id := [32]byte{byte(i), byte(i >> 8), byte(i >> 16), 1}
		holders := n.holdersOf(id, objectFetchProbeHolders)
		both := slices.Contains(holders[:movedReplication], n.myPubkey()) && slices.Contains(holders[:movedReplication], h.after[1].myPubkey())

		if both && !slices.Contains(holders, h.before.myPubkey()) {
			found = append(found, id)
		}
	}

	return found
}

// track makes every node hold the given version of an object for the committed one.
func (h *handover) track(id [32]byte, version uint64) {
	for _, n := range append([]*Node{h.before}, h.after...) {
		n.dag.TrackObject(id, version, movedReplication, 0, 0, trueOwner)
	}
}
