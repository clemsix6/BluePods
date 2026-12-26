package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"slices"
	"testing"
	"time"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

const (
	// movedVersion is the committed version of the object that changes hands.
	movedVersion = 5

	// movedReplication is its replication: with four holders, three make a quorum.
	movedReplication = 4
)

var (
	movedObject = [32]byte{1} // movedObject is the object that changes hands
	trueOwner   = [32]byte{2} // trueOwner is its owner on every honest node
	forgedOwner = [32]byte{3} // forgedOwner is its owner on a lying one
)

// previousHolder starts a node that answers, over real QUIC and with its real
// handlers, for the copy of movedObject it stores: the given version and owner, or
// nothing when version is zero.
func previousHolder(t *testing.T, version uint64, owner [32]byte) *Node {
	t.Helper()

	n := newFetchTestNode(t)

	key, err := aggregation.DeriveFromED25519(n.cfg.PrivateKey)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}

	n.attHandler = aggregation.NewHandler(n.state, key, n.storage, nil)
	if version > 0 {
		storeReplicatedObject(n.state, movedObject, owner, version, movedReplication)
	}

	n.setupRequestHandlers()
	if err := n.network.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}

	return n
}

// newHolder starts a node that now holds movedObject, has it committed at
// movedVersion, and stores no copy. It returns the node, connected to the previous
// holders, and their set.
func newHolder(t *testing.T, previous ...*Node) (*Node, *consensus.ValidatorSet) {
	t.Helper()

	n := newFetchTestNode(t)
	if err := n.network.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}

	var keys []consensus.Hash
	for _, holder := range previous {
		keys = append(keys, holder.myPubkey())
		if _, err := n.network.Connect(holder.network.Addr()); err != nil {
			t.Fatalf("connect: %v", err)
		}
	}

	n.dag = consensus.New(n.storage, consensus.NewValidatorSet([]consensus.Hash{n.myPubkey()}), nil, n.systemPod, 0, n.cfg.PrivateKey, n.state)
	t.Cleanup(func() { n.dag.Close() })

	n.isHolder = func([32]byte, uint16) bool { return true }
	n.dag.TrackObject(movedObject, movedVersion, movedReplication, 0, 0, trueOwner)

	return n, consensus.NewValidatorSet(keys)
}

// requireCopy checks which owner this node's copy of movedObject names, and at which
// version; a zero version means no copy.
func requireCopy(t *testing.T, n *Node, version uint64, owner [32]byte) {
	t.Helper()

	data := n.state.GetObject(movedObject)
	if version == 0 {
		if data != nil {
			t.Fatalf("a copy was stored: version %d", types.GetRootAsObject(data, 0).Version())
		}

		return
	}

	if data == nil {
		t.Fatal("no copy stored")
	}

	obj := types.GetRootAsObject(data, 0)
	if obj.Version() != version || [32]byte(obj.OwnerBytes()) != owner {
		t.Fatalf("copy at version %d owned by %x, want version %d owned by %x", obj.Version(), obj.OwnerBytes(), version, owner)
	}
}

// TestAdoptObject_NeedsQuorumOfPreviousHolders checks which answers of the previous
// holders make a new holder store its copy.
func TestAdoptObject_NeedsQuorumOfPreviousHolders(t *testing.T) {
	type copyHeld struct {
		version uint64   // version is the version stored, zero for none
		owner   [32]byte // owner is the owner stored
	}

	honest, liar, empty := copyHeld{movedVersion, trueOwner}, copyHeld{movedVersion, forgedOwner}, copyHeld{}
	behind := copyHeld{movedVersion - 1, trueOwner}

	cases := map[string]struct {
		holders []copyHeld // holders are what each previous holder stores
		adopted bool       // adopted is whether the new holder ends up with the object
	}{
		"all agree":                    {[]copyHeld{honest, honest, honest, honest}, true},
		"one lies":                     {[]copyHeld{liar, honest, honest, honest}, true},
		"one is behind":                {[]copyHeld{behind, honest, honest, honest}, true},
		"one lost it":                  {[]copyHeld{empty, honest, honest, honest}, true},
		"two lie":                      {[]copyHeld{liar, liar, honest, honest}, false},
		"one lies, the others lost it": {[]copyHeld{liar, empty, empty, empty}, false},
		"all are behind":               {[]copyHeld{behind, behind, behind, behind}, false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var holders []*Node
			for _, held := range tc.holders {
				holders = append(holders, previousHolder(t, held.version, held.owner))
			}

			n, previous := newHolder(t, holders...)

			if done := n.adoptObject(context.Background(), previous, movedObject); done != tc.adopted {
				t.Fatalf("search over = %v, want %v", done, tc.adopted)
			}

			if tc.adopted {
				requireCopy(t, n, movedVersion, trueOwner)
			} else {
				requireCopy(t, n, 0, [32]byte{})
			}
		})
	}
}

// answerCopy makes a holder keep attesting the object it stores, but answer a request
// for its copy with what copyOf returns.
func answerCopy(holder *Node, copyOf func() []byte) {
	holder.network.OnRequest(func(p *network.Peer, data []byte) ([]byte, error) {
		if network.IsClientMessage(data) {
			return network.EncodeGetObjectResp(&network.GetObjectResponse{Found: true, Data: copyOf()}), nil
		}

		return holder.attHandler.HandleRequest(p, data)
	})
}

// TestAdoptObject_LiarCannotGiveItsCopy checks a holder that attests the true object
// and then hands over another one is passed over for the next.
func TestAdoptObject_LiarCannotGiveItsCopy(t *testing.T) {
	otherOwner, otherVersion := newFetchTestNode(t), newFetchTestNode(t)
	storeReplicatedObject(otherOwner.state, movedObject, forgedOwner, movedVersion, movedReplication)
	storeReplicatedObject(otherVersion.state, movedObject, trueOwner, movedVersion+1, movedReplication)

	var holders []*Node
	for range movedReplication {
		holders = append(holders, previousHolder(t, movedVersion, trueOwner))
	}

	answerCopy(holders[0], func() []byte { return otherOwner.state.GetObject(movedObject) })
	answerCopy(holders[1], func() []byte { return otherVersion.state.GetObject(movedObject) })
	answerCopy(holders[2], func() []byte { return []byte{0xFF, 0xFF, 0xFF, 0x7F} })

	n, previous := newHolder(t, holders...)

	if !n.adoptObject(context.Background(), previous, movedObject) {
		t.Fatal("the honest copy was not found")
	}
	requireCopy(t, n, movedVersion, trueOwner)

	// With the honest holder silent, none of the others is believed.
	answerCopy(holders[3], func() []byte { return nil })
	n, previous = newHolder(t, holders...)

	if n.adoptObject(context.Background(), previous, movedObject) {
		t.Fatal("search over without an honest copy")
	}
	requireCopy(t, n, 0, [32]byte{})
}

// TestAdoptObject_FollowsCommits checks a copy fetched while rounds commit never
// replaces what they left: a newer version, or no object at all.
func TestAdoptObject_FollowsCommits(t *testing.T) {
	holders := []*Node{
		previousHolder(t, movedVersion, trueOwner), previousHolder(t, movedVersion, trueOwner),
		previousHolder(t, movedVersion, trueOwner), previousHolder(t, movedVersion, trueOwner),
	}

	t.Run("a newer version is stored", func(t *testing.T) {
		n, previous := newHolder(t, holders...)
		n.dag.TrackObject(movedObject, movedVersion+1, movedReplication, 0, 0, trueOwner)
		storeReplicatedObject(n.state, movedObject, trueOwner, movedVersion+1, movedReplication)

		if !n.adoptObject(context.Background(), previous, movedObject) {
			t.Fatal("search goes on for an object this node has")
		}
		requireCopy(t, n, movedVersion+1, trueOwner)
	})

	t.Run("an old copy was kept", func(t *testing.T) {
		n, previous := newHolder(t, holders...)
		storeReplicatedObject(n.state, movedObject, forgedOwner, movedVersion-1, movedReplication)

		if !n.adoptObject(context.Background(), previous, movedObject) {
			t.Fatal("the current copy was not found")
		}
		requireCopy(t, n, movedVersion, trueOwner)
	})

	t.Run("the version moves during the download", func(t *testing.T) {
		var holders []*Node
		for range movedReplication {
			holders = append(holders, previousHolder(t, movedVersion, trueOwner))
		}

		n, previous := newHolder(t, holders...)
		for _, holder := range holders {
			answerCopy(holder, func() []byte {
				n.dag.TrackObject(movedObject, movedVersion+1, movedReplication, 0, 0, trueOwner)
				return holder.state.GetObject(movedObject)
			})
		}

		if n.adoptObject(context.Background(), previous, movedObject) {
			t.Fatal("search over, though the copy is out of date")
		}
		requireCopy(t, n, 0, [32]byte{})
	})

	t.Run("no such object", func(t *testing.T) {
		n, previous := newHolder(t, holders...)

		if !n.adoptObject(context.Background(), previous, [32]byte{9}) {
			t.Fatal("search goes on for an object that does not exist")
		}
	})
}

// TestScanObjects_KeepsAsking checks a holder that catches up late still gives the
// object, and that ending the search ends it.
func TestScanObjects_KeepsAsking(t *testing.T) {
	holders := []*Node{
		previousHolder(t, movedVersion, trueOwner), previousHolder(t, movedVersion, trueOwner),
		previousHolder(t, movedVersion-1, trueOwner), previousHolder(t, 0, trueOwner),
	}
	n, previous := newHolder(t, holders...)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		n.scanObjects(ctx, previous)
	}()

	time.Sleep(objectScanPause / 2)
	requireCopy(t, n, 0, [32]byte{})
	storeReplicatedObject(holders[2].state, movedObject, trueOwner, movedVersion, movedReplication)

	select {
	case <-ended:
	case <-time.After(3 * objectScanPause):
		t.Fatal("search still running")
	}
	requireCopy(t, n, movedVersion, trueOwner)

	n.dag.TrackObject(movedObject, movedVersion+1, movedReplication, 0, 0, trueOwner)
	ended = make(chan struct{})
	go func() {
		defer close(ended)
		n.scanObjects(ctx, previous)
	}()
	cancel()

	select {
	case <-ended:
	case <-time.After(objectScanPause):
		t.Fatal("search went on after its end was asked")
	}
}

// TestScanObjects_LeavesSingletons checks a singleton is never fetched: no holder
// attests one.
func TestScanObjects_LeavesSingletons(t *testing.T) {
	n, previous := newHolder(t, previousHolder(t, movedVersion, trueOwner))
	n.dag.TrackObject(movedObject, movedVersion, 0, 0, 0, trueOwner)

	n.scanObjects(context.Background(), previous)
	requireCopy(t, n, 0, [32]byte{})
}

// holds returns a holder check that always gives the same answer.
func holds(answer bool) func([32]byte, uint16) bool {
	return func([32]byte, uint16) bool { return answer }
}

// awaitNode waits for a condition of a running node.
func awaitNode(t *testing.T, what string, met func() bool) {
	t.Helper()

	for deadline := time.Now().Add(30 * time.Second); !met(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// registerValidator submits the registration of a new validator that never runs.
func registerValidator(t *testing.T, n *Node) {
	t.Helper()

	pub, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	bls, err := aggregation.DeriveFromED25519(key)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}

	n.dag.SubmitTx(genesis.WrapInATX(genesis.BuildRegisterValidatorRawTx(
		key, n.systemPod, "127.0.0.1:1", bls.PublicKeyBytes(), bls.ProveKeyPossession([32]byte(pub)), [32]byte{},
	)))
}

// onlyHolderBefore starts a node, reachable over the network, that was the only holder
// of every object during the first epoch. It returns once the next one has begun, with
// others more validators to share the objects with.
func onlyHolderBefore(t *testing.T, others int, epochLength uint64) *Node {
	t.Helper()

	n := newFetchTestNode(t)
	n.cfg.Bootstrap, n.cfg.MinValidators, n.cfg.EpochLength = true, 1, epochLength
	n.cfg.TransitionGrace, n.cfg.TransitionBuffer = 1, 1

	if err := n.initConsensus(); err != nil {
		t.Fatalf("start consensus: %v", err)
	}
	t.Cleanup(func() { n.dag.Close() })

	n.setupRequestHandlers()
	if err := n.network.Start(); err != nil {
		t.Fatalf("start network: %v", err)
	}

	for range others {
		registerValidator(t, n)
	}
	awaitNode(t, "the epoch changes", func() bool { return n.dag.Epoch() > 0 })

	if got := n.dag.EpochHolders().Len(); got != others+1 {
		t.Fatalf("%d validators in the new epoch, want %d", got, others+1)
	}

	return n
}

// TestAttests_HoldersOfThePreviousEpoch checks a node still answers for the objects it
// held one epoch before, and for nothing it held in neither.
func TestAttests_HoldersOfThePreviousEpoch(t *testing.T) {
	n := onlyHolderBefore(t, 0, 5)

	n.isHolder = holds(false)
	if !n.attests(movedObject, 1) {
		t.Fatal("no longer answers for an object it held one epoch before")
	}

	n.isHolder = holds(true)
	if !n.attests(movedObject, 1) {
		t.Fatal("does not answer for an object it holds")
	}

	stranger := newFetchTestNode(t)
	stranger.isHolder, stranger.dag = holds(false), n.dag
	if stranger.attests(movedObject, 1) {
		t.Fatal("answers for an object it never held")
	}
}

// objectNotAskedFrom returns an object none of whose holders a read asks is the given node.
func objectNotAskedFrom(t *testing.T, n *Node) [32]byte {
	t.Helper()

	for i := range 1000 {
		id := [32]byte{byte(i), byte(i >> 8), 1}
		if !slices.Contains(n.holdersOf(id, objectFetchProbeHolders), n.myPubkey()) {
			return id
		}
	}

	t.Fatal("the node is asked for every object")

	return [32]byte{}
}

// TestHandleGetObject_WhileHoldersChange checks an object stays readable while those that
// now hold it have no copy yet: from the node that held it before, and through any other.
// A copy that fell behind the committed version is not given for the object.
func TestHandleGetObject_WhileHoldersChange(t *testing.T) {
	before := onlyHolderBefore(t, 2*objectFetchProbeHolders, 20)
	id := objectNotAskedFrom(t, before)
	before.dag.TrackObject(id, movedVersion, movedReplication, 0, 0, trueOwner)

	reader := newFetchTestNode(t)
	if err := reader.network.Start(); err != nil {
		t.Fatalf("start reader: %v", err)
	}
	if _, err := reader.network.Connect(before.network.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	reader.dag, reader.isHolder = before.dag, holds(false)

	for version, readable := range map[uint64]bool{movedVersion: true, movedVersion - 1: false} {
		storeReplicatedObject(before.state, id, trueOwner, version, movedReplication)

		for name, n := range map[string]*Node{"the former holder": before, "another node": reader} {
			if got := routedGetObject(t, n, id).Found; got != readable {
				t.Errorf("copy at version %d of %d, read from %s: found = %v, want %v", version, movedVersion, name, got, readable)
			}
		}
	}
}
