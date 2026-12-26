package main

import (
	"context"
	"slices"
	gosync "sync"
	"time"

	"BluePods/internal/attest"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

const (
	// maxObjectFetches caps how many objects are searched for at once after an epoch
	// change, each of them asking several nodes.
	maxObjectFetches = 16

	// objectScanPause is how long the search waits before asking again for the objects
	// it could not get: their holders may still be applying the rounds this node has.
	objectScanPause = 3 * time.Second
)

// attests reports whether this node answers for an object: as one of its holders, or
// as one of its holders of the epoch before, from whom those that replaced them take
// their copy.
func (n *Node) attests(id [32]byte, replication uint16) bool {
	if n.isHolder(id, replication) {
		return true
	}

	return slices.Contains(n.formerHolders(id, replication), n.myPubkey())
}

// formerHolders returns the validators that held an object in the epoch before.
func (n *Node) formerHolders(id [32]byte, replication uint16) []consensus.Hash {
	epoch := n.dag.Epoch()
	if epoch == 0 {
		return nil
	}

	previous, ok := n.dag.HoldersForEpoch(epoch - 1)
	if !ok {
		return nil
	}

	return attest.ComputeHolders(previous, id, int(replication))
}

// startObjectScan starts the search, in the background, for the objects the given
// epoch hands to this node, and gives up the search of the epoch before. It is called
// on the commit path, so it waits for neither.
func (n *Node) startObjectScan(epoch uint64) {
	previous, ok := n.dag.HoldersForEpoch(epoch - 1)
	if !ok {
		logger.Warn("epoch scan: holders of the previous epoch unknown", "epoch", epoch)
		return
	}

	if n.endScans != nil {
		n.endScans()
	}

	ctx, cancel := context.WithCancel(context.Background())
	n.endScans = cancel

	n.scans.Add(1)
	go func() {
		defer n.scans.Done()
		n.scanObjects(ctx, previous)
	}()
}

// stopObjectScans ends the searches and waits for them, so none of them reads the
// state once it is closed.
func (n *Node) stopObjectScans() {
	if n.endScans != nil {
		n.endScans()
	}

	n.scans.Wait()
}

// scanObjects gets this node a current copy of every object it now holds and lacks,
// asking the holders of the previous epoch until it has them all or ctx ends.
//
// Singletons are left out: every validator holds them from its first synchronization
// on, so they never move, and no holder attests them. The objects this node no longer
// holds stay in place: their next holders may still ask for them.
func (n *Node) scanObjects(ctx context.Context, previous *consensus.ValidatorSet) {
	holdsReplicated := func(id [32]byte, replication uint16) bool {
		return replication > 0 && n.isHolder(id, replication)
	}

	missing := n.dag.ScanObjects(holdsReplicated, n.hasCurrentCopy).NeedFetch

	for {
		missing = n.adoptObjects(ctx, previous, missing)
		if len(missing) == 0 {
			return
		}

		logger.Debug("epoch scan: objects still missing", "count", len(missing))

		select {
		case <-ctx.Done():
			return
		case <-time.After(objectScanPause):
		}
	}
}

// hasCurrentCopy reports whether this node stores the object at its committed version.
// A copy kept from an epoch when it held the object may have fallen behind since.
func (n *Node) hasCurrentCopy(id [32]byte) bool {
	version, _, tracked := n.dag.TrackedObject(id)
	data := n.state.GetObject(id)

	return tracked && data != nil && types.GetRootAsObject(data, 0).Version() == version
}

// adoptObjects tries once to adopt each object, several at a time, and returns those
// still missing.
func (n *Node) adoptObjects(ctx context.Context, previous *consensus.ValidatorSet, ids []consensus.Hash) []consensus.Hash {
	var (
		missing []consensus.Hash
		mu      gosync.Mutex
		tries   gosync.WaitGroup
	)

	slots := make(chan struct{}, maxObjectFetches)

	for _, id := range ids {
		slots <- struct{}{}
		tries.Go(func() {
			defer func() { <-slots }()

			if n.adoptObject(ctx, previous, id) {
				return
			}

			mu.Lock()
			defer mu.Unlock()
			missing = append(missing, id)
		})
	}

	tries.Wait()

	return missing
}

// adoptObject stores a copy of the object attested by a quorum of its previous
// holders at its committed version. It reports whether the search for it is over: the
// copy is stored, or nothing needs it any more.
//
// The network is asked while rounds keep committing, so the object can change or
// disappear meanwhile: the copy is stored only if it is still the committed version.
func (n *Node) adoptObject(ctx context.Context, previous *consensus.ValidatorSet, id consensus.Hash) bool {
	version, replication, tracked := n.dag.TrackedObject(id)
	if !tracked || n.hasCurrentCopy(id) {
		return true
	}

	holders := attest.ComputeHolders(previous, id, int(replication))

	hash, ok := n.attestedHash(ctx, holders, id, version)
	if !ok {
		return false
	}

	data := n.fetchAttested(ctx, holders, id, hash)
	if data == nil {
		return false
	}

	return n.dag.IfObjectAt(id, version, func() {
		if n.hasCurrentCopy(id) {
			return
		}

		n.state.SetObject(data)
		events.ObjectAdopted(id, version)
	})
}

// fetchFromFormerHolder returns the copy of an object that one of its holders of the epoch
// before still has at the committed version, or nil. It lets a client read the object
// while those that replace them are getting their copy.
func (n *Node) fetchFromFormerHolder(id [32]byte, request []byte) []byte {
	version, replication, tracked := n.dag.TrackedObject(id)
	if !tracked {
		return nil
	}

	for _, holder := range n.formerHolders(id, replication) {
		if holder == n.myPubkey() {
			continue
		}

		data := n.requestObjectFrom(context.Background(), holder, request)
		if isObject(data, id) && types.GetRootAsObject(data, 0).Version() >= version {
			return data
		}
	}

	return nil
}

// attestedHash asks every holder what it holds under the given ID and version, and
// returns the object hash a quorum of them answers. A connection to a holder proves
// its key, so its answer needs no signature check.
func (n *Node) attestedHash(ctx context.Context, holders []consensus.Hash, id consensus.Hash, version uint64) (hash [32]byte, ok bool) {
	request := attest.EncodeRequest(&attest.AttestationRequest{ObjectID: id, Version: version})
	answers := make(chan []byte, len(holders))

	for _, holder := range holders {
		go func() { answers <- n.requestHolder(ctx, holder, request) }()
	}

	votes := make(map[[32]byte]int)
	for range holders {
		answer, err := attest.DecodePositiveResponse(<-answers)
		if err != nil {
			continue
		}

		votes[answer.Hash]++
		if votes[answer.Hash] >= attest.QuorumSize(len(holders)) {
			return answer.Hash, true
		}
	}

	return [32]byte{}, false
}

// fetchAttested returns the first copy among the holders' whose hash is the attested
// one, or nil when none of them gives it.
func (n *Node) fetchAttested(ctx context.Context, holders []consensus.Hash, id consensus.Hash, hash [32]byte) []byte {
	req := buildHolderObjectRequest(id)
	request := network.EncodeGetObject(&req)

	for _, holder := range holders {
		data := n.requestObjectFrom(ctx, holder, request)
		if isObject(data, id) && attest.ComputeObjectHash(types.GetRootAsObject(data, 0)) == hash {
			return data
		}
	}

	return nil
}
