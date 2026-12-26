package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"log/slog"
	gosync "sync"
	"sync/atomic"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/events/eventstest"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// answer makes a node answer every request for an object with what reply returns, or not
// at all when it fails.
func answer(n *Node, reply func(id [32]byte) ([]byte, error)) {
	n.network.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) {
		req, err := network.DecodeGetObject(data)
		if err != nil {
			return nil, err
		}

		object, err := reply(req.ObjectID)
		if err != nil {
			return nil, err
		}

		return encodeObjectResp(object), nil
	})
}

// requireCopy checks the version and the owner of a node's copy of an object; version
// zero stands for no copy.
func requireCopy(t *testing.T, n *Node, id [32]byte, version uint64, owner [32]byte) {
	t.Helper()

	data := n.state.GetObject(id)
	if data == nil {
		if version != 0 {
			t.Fatal("no copy stored")
		}
		return
	}

	obj := types.GetRootAsObject(data, 0)
	if obj.Version() != version || [32]byte(obj.OwnerBytes()) != owner {
		t.Fatalf("copy at version %d owned by %x, want version %d owned by %x", obj.Version(), obj.OwnerBytes()[:1], version, owner[:1])
	}
}

// adopt searches once for an object and reports whether the search is over.
func adopt(n *Node, id [32]byte) bool {
	return n.adoptObject(context.Background(), &gosync.Map{}, id)
}

// TestScanObjects_AsksTheHoldersOfTheEpochBefore checks a new holder gets the objects it
// lacks, or has an old copy of, from the one node that has them.
func TestScanObjects_AsksTheHoldersOfTheEpochBefore(t *testing.T) {
	h := newHandover(t)
	n := h.after[0]

	kept := h.objects(t, 2)[1]
	h.track(kept, movedVersion)
	storeReplicatedObject(n.state, kept, oldOwner, movedVersion-1, movedReplication)

	for _, id := range []consensus.Hash{h.object, kept} {
		storeReplicatedObject(h.before.state, id, trueOwner, movedVersion, movedReplication)
	}

	var buf eventstest.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, nil)))
	defer slog.SetDefault(old)

	n.scanObjects(context.Background())

	requireCopy(t, n, h.object, movedVersion, trueOwner)
	requireCopy(t, n, kept, movedVersion, trueOwner)
	assertEventEmitted(t, &buf, events.EvObjectAdopted)
}

// TestAdoptObject_AsksTheOtherHolders checks a new holder that the former ones cannot help
// asks the others that hold the object with it: they may have it already.
func TestAdoptObject_AsksTheOtherHolders(t *testing.T) {
	h := newHandover(t)
	h.track(h.object, movedVersion+1)
	storeReplicatedObject(h.before.state, h.object, oldOwner, movedVersion, movedReplication)
	storeReplicatedObject(h.after[1].state, h.object, trueOwner, movedVersion+1, movedReplication)

	if !adopt(h.after[0], h.object) {
		t.Fatal("the current copy was not found")
	}
	requireCopy(t, h.after[0], h.object, movedVersion+1, trueOwner)
}

// TestAdoptObject_RefusesABadCopy checks what a lying or late node gives is not stored, and
// that the object is still searched for.
func TestAdoptObject_RefusesABadCopy(t *testing.T) {
	h := newHandover(t)
	n, source := h.after[0], newFetchTestNode(t)

	object := func(id [32]byte, version uint64, replication uint16) []byte {
		storeReplicatedObject(source.state, id, oldOwner, version, replication)
		return source.state.GetObject(id)
	}
	good := object(h.object, movedVersion, movedReplication)

	for name, data := range map[string][]byte{
		"an old version":       object(h.object, movedVersion-1, movedReplication),
		"a version to come":    object(h.object, movedVersion+1, movedReplication),
		"another replication":  object(h.object, movedVersion, movedReplication+1),
		"another object":       object([32]byte{9}, movedVersion, movedReplication),
		"not an object":        {0xFF, 0xFF, 0xFF, 0x7F},
		"the start of a copy":  good[:len(good)/2],
		"an empty object":      {},
		"nothing at that name": nil,
	} {
		answer(h.before, func([32]byte) ([]byte, error) { return data, nil })

		if adopt(n, h.object) {
			t.Errorf("%s: the search ended", name)
		}
		if n.state.GetObject(h.object) != nil {
			t.Fatalf("%s: stored", name)
		}
	}
}

// TestAdoptObject_FollowsCommits checks a copy never undoes what rounds did to the object
// before or during its download.
func TestAdoptObject_FollowsCommits(t *testing.T) {
	h := newHandover(t)
	n := h.after[0]
	storeReplicatedObject(h.before.state, h.object, oldOwner, movedVersion, movedReplication)
	copied := h.before.state.GetObject(h.object)

	during := func(change func()) {
		answer(h.before, func([32]byte) ([]byte, error) {
			change()
			return copied, nil
		})
	}

	during(func() { n.dag.TrackObject(h.object, movedVersion+1, movedReplication, 0, 0, trueOwner) })
	if adopt(n, h.object) {
		t.Error("changed during the download: the search ended without the new version")
	}
	requireCopy(t, n, h.object, 0, [32]byte{})

	n.dag.TrackObject(h.object, movedVersion, movedReplication, 0, 0, trueOwner)
	during(func() {
		n.dag.TrackObject(h.object, movedVersion+1, movedReplication, 0, 0, trueOwner)
		storeReplicatedObject(n.state, h.object, trueOwner, movedVersion+1, movedReplication)
	})
	adopt(n, h.object)
	requireCopy(t, n, h.object, movedVersion+1, trueOwner)

	during(func() { t.Error("asked for an object this node has") })
	if !adopt(n, h.object) {
		t.Error("already stored: the search goes on")
	}
	requireCopy(t, n, h.object, movedVersion+1, trueOwner)
}

// TestAdoptObject_LeavesWhatNobodyNeeds checks no node is asked for a deleted object, nor
// for a singleton, which every validator has.
func TestAdoptObject_LeavesWhatNobodyNeeds(t *testing.T) {
	h := newHandover(t)
	n, singleton := h.after[0], [32]byte{8}
	n.dag.TrackObject(singleton, movedVersion, 0, 0, 0, trueOwner)

	for _, node := range []*Node{h.before, h.after[1]} {
		answer(node, func([32]byte) ([]byte, error) {
			t.Error("a node was asked")
			return nil, nil
		})
	}

	for name, id := range map[string][32]byte{"deleted": {9}, "singleton": singleton} {
		if !adopt(n, id) {
			t.Errorf("%s: the search goes on", name)
		}
	}
}

// TestStoreCopy_ReplacesNothingNewer checks the last look at the object, once no round can
// change it any more: this node may have executed a change in the meantime.
func TestStoreCopy_ReplacesNothingNewer(t *testing.T) {
	h := newHandover(t)
	n := h.after[0]
	storeReplicatedObject(h.before.state, h.object, oldOwner, movedVersion, movedReplication)
	storeReplicatedObject(n.state, h.object, trueOwner, movedVersion, movedReplication)

	if !n.storeCopy(h.object, h.before.state.GetObject(h.object)) {
		t.Error("a node that has the object is said to lack it")
	}
	requireCopy(t, n, h.object, movedVersion, trueOwner)

	if n.storeCopy([32]byte{9}, h.before.state.GetObject(h.object)) {
		t.Error("a copy was stored for an object that does not exist")
	}
}

// TestAdoptObjects_BoundsItsRequests checks how many requests a pass over many objects
// makes: a few at a time, and hardly any to a node that does not answer. The next pass
// asks that node again.
func TestAdoptObjects_BoundsItsRequests(t *testing.T) {
	h := newHandover(t)

	ids := h.objects(t, 4*maxObjectSearches)
	for _, id := range ids {
		h.track(id, movedVersion)
	}

	var silent, open, most atomic.Int64
	answer(h.before, func([32]byte) ([]byte, error) {
		silent.Add(1)
		return nil, errors.New("no answer")
	})
	answer(h.after[1], func([32]byte) ([]byte, error) {
		now := open.Add(1)
		defer open.Add(-1)
		for seen := most.Load(); now > seen && !most.CompareAndSwap(seen, now); seen = most.Load() {
		}
		time.Sleep(20 * time.Millisecond)
		return nil, nil
	})

	if missing := h.after[0].adoptObjects(context.Background(), ids); len(missing) != len(ids) {
		t.Fatalf("%d objects missing, want %d", len(missing), len(ids))
	}
	if got := most.Load(); got > maxObjectSearches {
		t.Errorf("%d requests at once, want at most %d", got, maxObjectSearches)
	}
	if got := silent.Load(); got == 0 || got > maxObjectSearches {
		t.Errorf("a node that does not answer was asked %d times, want at most %d", got, maxObjectSearches)
	}

	asked := silent.Load()
	h.after[0].adoptObjects(context.Background(), ids[:1])
	if silent.Load() == asked {
		t.Error("the next pass did not ask that node again")
	}
}

// TestScanObjects_KeepsAsking checks an object nobody gives yet is asked for again, less
// and less often, until a node gives it.
func TestScanObjects_KeepsAsking(t *testing.T) {
	h := newHandover(t)
	storeReplicatedObject(h.before.state, h.object, trueOwner, movedVersion, movedReplication)

	var asked []time.Time
	answer(h.before, func([32]byte) ([]byte, error) {
		asked = append(asked, time.Now())
		if len(asked) < 3 {
			return nil, nil
		}
		return h.before.state.GetObject(h.object), nil
	})

	h.after[0].scanObjects(context.Background())

	requireCopy(t, h.after[0], h.object, movedVersion, trueOwner)
	if len(asked) != 3 {
		t.Fatalf("asked %d times, want 3", len(asked))
	}
	if first, second := asked[1].Sub(asked[0]), asked[2].Sub(asked[1]); first < firstSearchPause || second < 2*firstSearchPause {
		t.Errorf("asked again after %v, then %v", first, second)
	}
}

// TestObjectScan_Ends checks a search that cannot succeed ends when the next one starts,
// and when the node closes.
func TestObjectScan_Ends(t *testing.T) {
	h := newHandover(t)
	n := h.after[0]

	asked := make(chan struct{}, 100)
	answer(h.before, func([32]byte) ([]byte, error) {
		asked <- struct{}{}
		return nil, nil
	})

	n.startObjectScan()
	<-asked
	n.startObjectScan()
	<-asked
	n.stopObjectScan()

	ended := make(chan struct{})
	go func() {
		defer close(ended)
		n.scans.Wait()
	}()

	select {
	case <-ended:
	case <-time.After(firstSearchPause / 2):
		t.Fatal("a search goes on")
	}

	if missing := n.adoptObjects(canceled(), []consensus.Hash{h.object}); len(missing) != 0 || len(asked) != 0 {
		t.Error("a search told to end asked for one more object")
	}
}

// canceled returns a context that has already ended.
func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	return ctx
}

// TestClose_EndsTheObjectScan closes a node in the middle of a search that cannot succeed.
func TestClose_EndsTheObjectScan(t *testing.T) {
	h := newHandover(t)

	_, key, _ := ed25519.GenerateKey(rand.Reader)
	n, _ := newFetchTestNodeAt(t, t.TempDir(), key)
	joinSecondEpoch(t, n)
	n.isHolder = func([32]byte, uint16) bool { return true }
	n.dag.TrackObject(h.object, movedVersion, movedReplication, 0, 0, trueOwner)

	asked := make(chan struct{}, 100)
	answer(h.before, func([32]byte) ([]byte, error) {
		asked <- struct{}{}
		return nil, nil
	})
	if _, err := n.network.Connect(h.before.network.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	n.startObjectScan()
	<-asked

	closed := make(chan error, 1)
	go func() { closed <- n.Close() }()

	select {
	case err := <-closed:
		if err != nil {
			t.Fatalf("close: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the search holds the node back")
	}
}

// TestInitAggregation_ResumesTheObjectScan checks a node that starts inside an epoch looks
// for the objects it holds in it and lacks: it stopped before it had them all.
func TestInitAggregation_ResumesTheObjectScan(t *testing.T) {
	h := newHandover(t)
	n := h.after[0]
	storeReplicatedObject(h.before.state, h.object, trueOwner, movedVersion, movedReplication)

	n.initAggregation(n.dag.EpochHolders())
	defer n.scans.Wait()
	defer n.stopObjectScan()

	awaitNode(t, "the object is found", func() bool { return n.state.GetObject(h.object) != nil })
	requireCopy(t, n, h.object, movedVersion, trueOwner)
}
