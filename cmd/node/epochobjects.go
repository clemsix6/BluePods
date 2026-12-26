package main

import (
	"bytes"
	"context"
	"slices"
	gosync "sync"
	"time"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

const (
	// maxObjectSearches caps how many objects are searched for at once, so an epoch
	// change does not flood the nodes that hold them.
	maxObjectSearches = 16

	// firstSearchPause is how long the search waits before asking again for the objects
	// it could not get: those that have them may still be applying the rounds this node
	// has. The pause doubles each time, so an object nobody has costs little.
	firstSearchPause = time.Second

	// longestSearchPause is where the pause stops growing.
	longestSearchPause = time.Minute
)

// startObjectScan starts the search, in the background, for the objects this node holds
// in the epoch it is in and has no current copy of. It gives up the search of the epoch
// before, and waits for neither, so the commit path can call it.
func (n *Node) startObjectScan() {
	n.stopObjectScan()

	ctx, cancel := context.WithCancel(context.Background())
	n.endScan = cancel

	n.scans.Go(func() { n.scanObjects(ctx) })
}

// stopObjectScan tells the search to end, if there is one. It does not wait for it.
func (n *Node) stopObjectScan() {
	if n.endScan != nil {
		n.endScan()
	}
}

// scanObjects gets this node a current copy of every object it holds and lacks, or has
// an old copy of. It asks until it has them all or ctx ends. The objects this node no
// longer holds stay in place: those that hold them now may still ask for them.
func (n *Node) scanObjects(ctx context.Context) {
	hasCopy := func(id [32]byte) bool { return n.currentCopy(id) != nil }
	missing := n.dag.ScanObjects(n.isHolder, hasCopy).NeedFetch

	for pause := firstSearchPause; ; pause = min(2*pause, longestSearchPause) {
		missing = n.adoptObjects(ctx, missing)
		if len(missing) == 0 {
			return
		}

		logger.Debug("epoch scan: objects still missing", "count", len(missing))

		select {
		case <-ctx.Done():
			return
		case <-time.After(pause):
		}
	}
}

// adoptObjects searches once for each object, several at a time, and returns those still
// missing. A node that does not answer is not asked again before the next pass: it must
// not delay every object it is thought to have.
func (n *Node) adoptObjects(ctx context.Context, ids []consensus.Hash) []consensus.Hash {
	var (
		silent   gosync.Map       // silent holds the nodes that did not answer
		searches gosync.WaitGroup // searches tracks the objects being searched for
		mu       gosync.Mutex     // mu guards missing
		missing  []consensus.Hash
	)

	slots := make(chan struct{}, maxObjectSearches)

	for _, id := range ids {
		if ctx.Err() != nil {
			break
		}

		slots <- struct{}{}
		searches.Go(func() {
			defer func() { <-slots }()

			if n.adoptObject(ctx, &silent, id) {
				return
			}

			mu.Lock()
			defer mu.Unlock()
			missing = append(missing, id)
		})
	}

	searches.Wait()

	return missing
}

// adoptObject asks the nodes that may have an object, one after the other, until one
// gives a copy this node can store. It reports whether the search is over: the copy is
// stored, or nothing needs it any more. A singleton is never searched for: every
// validator has them all from its first synchronization on.
//
// The holders of the epoch before come first, since they are the ones that have it.
// Those of this epoch follow: the object may have changed since the epoch began.
func (n *Node) adoptObject(ctx context.Context, silent *gosync.Map, id consensus.Hash) bool {
	_, replication, tracked := n.dag.TrackedObject(id)
	if !tracked || replication == 0 || n.currentCopy(id) != nil {
		return true
	}

	req := buildHolderObjectRequest(id)
	request := network.EncodeGetObject(&req)

	for _, node := range n.othersAmong(n.formerHolders(id, int(replication)), n.holdersOf(id, int(replication))) {
		if ctx.Err() != nil {
			return false
		}
		if _, known := silent.Load(node); known {
			continue
		}

		answer := n.requestHolder(ctx, node, request)
		if answer == nil {
			silent.Store(node, true)
			continue
		}
		if n.storeCopy(id, objectIn(answer)) {
			return true
		}
	}

	return false
}

// storeCopy stores a copy of an object another node gave, and reports whether this node
// now has a current one. Rounds kept committing while the network was asked, so the copy
// is only written if it is the committed version at that very moment: it can neither
// replace a newer one nor bring a deleted object back.
func (n *Node) storeCopy(id consensus.Hash, data []byte) bool {
	version, replication, tracked := n.dag.TrackedObject(id)
	if !tracked || !isCurrentCopy(data, id, version, replication) {
		return false
	}

	given := types.GetRootAsObject(data, 0).Version()

	return n.dag.IfObjectAt(id, given, func() {
		if n.currentCopy(id) != nil {
			return
		}

		n.state.SetObject(data)
		events.ObjectAdopted(id, given)
	})
}

// currentCopy returns this node's copy of a replicated object, or nil when it has none or
// an old one. A copy kept from an epoch when it held the object may have fallen behind.
//
// The committed version is read first: a round that lands in between can then only make
// the copy newer than it.
func (n *Node) currentCopy(id [32]byte) []byte {
	if n.dag == nil {
		return nil
	}

	version, replication, tracked := n.dag.TrackedObject(id)
	if !tracked {
		return nil
	}

	data := n.state.GetObject(id)
	if !isCurrentCopy(data, id, version, replication) {
		return nil
	}

	return data
}

// isCurrentCopy decides whether data is a good copy of an object, given what every node
// tracks of it: its committed version, or a later one, which a node ahead of this one may
// have. It is the only judge of a copy, whether this node has it, gives it or is given it.
//
// TODO: compare the content too, once every node tracks a hash of it. Until then a node
// can invent the content of an object it is asked for.
func isCurrentCopy(data []byte, id [32]byte, version uint64, replication uint16) bool {
	if !isObject(data, id) {
		return false
	}

	obj := types.GetRootAsObject(data, 0)

	return obj.Version() >= version && obj.Replication() == replication
}

// isObject reports whether data is a well-formed object with the given ID. An answer from
// another node is bytes from outside, and reading malformed ones panics: every field is
// read here, so nothing that comes after can.
func isObject(data []byte, id [32]byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	return bytes.Equal(types.GetRootAsObject(data, 0).UnPack().Id, id[:])
}

// formerHolders returns the validators that held an object in the epoch before.
func (n *Node) formerHolders(id [32]byte, replication int) []consensus.Hash {
	epoch := n.dag.Epoch()
	if epoch == 0 {
		return nil
	}

	validators, ok := n.dag.HoldersForEpoch(epoch - 1)
	if !ok {
		return nil
	}

	return aggregation.NewRendezvous(validators).ComputeHolders(id, replication)
}

// othersAmong returns the nodes of both lists in order, each once and this one left out.
func (n *Node) othersAmong(first, then []consensus.Hash) []consensus.Hash {
	var others []consensus.Hash

	for _, node := range slices.Concat(first, then) {
		if node != n.myPubkey() && !slices.Contains(others, node) {
			others = append(others, node)
		}
	}

	return others
}
