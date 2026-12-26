package main

import (
	"context"
	"iter"
	"math/rand/v2"
	"slices"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// objectFetchPatience is how long a holder has to answer before the next one is asked too.
// Objects are small, so asking one more than needed costs little, and every holder must have
// had its turn well before the search times out.
const objectFetchPatience = 300 * time.Millisecond

// fetchObjectFromHolder fetches an object from one of its computed holders over the
// persistent QUIC mesh, or returns nil when none has it. It asks each holder for its own
// copy (the remote handler returns not-found rather than re-routing), preventing cascades.
//
// A holder may lie, so a copy is only kept if it can be the object this node tracks. One
// older than that is kept aside: its holder may just be late, and it is better than none.
//
// TODO: compare the content too, once every node keeps a hash of it. Until then a holder
// can still invent the content of an object it is asked for.
func (n *Node) fetchObjectFromHolder(id [32]byte) []byte {
	if n.dag == nil {
		return nil
	}

	version, replication, tracked := n.dag.TrackedObject(id)
	holders := objectFetchProbeHolders
	if tracked {
		holders = int(replication)
	}

	var late []byte
	var lateVersion uint64

	for data := range n.askHolders(n.holdersToAsk(id, holders), id) {
		if data == nil {
			if late != nil {
				break
			}
			continue
		}

		if !isObject(data, id) || (tracked && types.GetRootAsObject(data, 0).Replication() != replication) {
			logger.Warn("a holder answered with something else than the object", "id_prefix", id[:4])
			continue
		}

		found := types.GetRootAsObject(data, 0).Version()
		if found >= version {
			return data
		}
		if late == nil || found > lateVersion {
			late, lateVersion = data, found
		}
	}

	return late
}

// holdersToAsk returns the nodes to ask for an object, in order: its holders first, drawn at
// random so that the reads are spread and no holder can stand in the way of every one of
// them. The nodes ranked next follow, since an earlier holder keeps its copy for a while.
// A replication of 0 means that every validator holds the object.
func (n *Node) holdersToAsk(id [32]byte, replication int) []consensus.Hash {
	if replication == 0 {
		replication = n.dag.EpochHoldersCount()
	}

	nodes := n.holdersOf(id, max(replication, objectFetchProbeHolders))
	holders := nodes[:min(replication, len(nodes))]
	rand.Shuffle(len(holders), func(i, j int) { holders[i], holders[j] = holders[j], holders[i] })

	own := n.myPubkey()
	nodes = slices.DeleteFunc(nodes, func(node consensus.Hash) bool { return node == own })

	return nodes[:min(objectFetchProbeHolders, len(nodes))]
}

// askHolders asks each node for its copy of an object, and yields the answers as they come,
// unchecked. The next node is asked as soon as one has answered, or once the last one asked
// has been silent for a while: a silent node only costs that delay. Once every node has been
// asked, it yields nil each time that delay passes with no answer.
func (n *Node) askHolders(nodes []consensus.Hash, id [32]byte) iter.Seq[[]byte] {
	return func(yield func([]byte) bool) {
		ctx, cancel := context.WithTimeout(context.Background(), interNodeFetchTimeout)
		defer cancel()

		req := buildHolderObjectRequest(id)
		reqBytes := network.EncodeGetObject(&req)
		answers := make(chan []byte, len(nodes))

		for waiting := 0; waiting > 0 || len(nodes) > 0; {
			allAsked := len(nodes) == 0
			if !allAsked {
				node := nodes[0]
				nodes = nodes[1:]
				waiting++
				go func() { answers <- n.requestObjectFrom(ctx, node, reqBytes) }()
			}

			select {
			case data := <-answers:
				waiting--
				if data != nil && !yield(data) {
					return
				}
			case <-time.After(objectFetchPatience):
				if allAsked && !yield(nil) {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
}
