package consensus

import (
	"bytes"
	"slices"
	"time"
)

// stormNode is an honest member. It builds each vertex over what it holds, as production
// does, so a hostile vertex it stored gets cited and spreads.
type stormNode struct {
	*ingressNode
	storm    *ingressStorm
	self     testValidator // self is the member's key
	away     bool          // away is set while the node is out of touch with everyone
	asking   map[Hash]bool // asking holds the hashes with a request in flight
	spanning bool          // spanning is set while a request for a span of rounds is in flight
}

// newStormNode builds the node of a committee member and wires its requests to the storm.
func newStormNode(s *ingressStorm, self testValidator) *stormNode {
	node := &stormNode{ingressNode: newIngressNode(s.t, s.committee), storm: s, self: self, asking: make(map[Hash]bool)}
	node.privKey, node.pubKey = self.privKey, self.pubKey
	node.vertexFetcher = node

	return node
}

// turn does what the background loops do: retry the buffer, produce, decide. Deciding is
// what sends the requests of a stalled node, and nothing here looks at what it decides.
func (n *stormNode) turn() {
	n.processPendingVertices()
	n.produce()
	n.decide()
}

// produce follows produceVertex step by step, except that the vertex bears no time and
// lists its parents by hash, so that a seed replays the same bytes. A node that cannot
// produce announces its last vertex again.
func (n *stormNode) produce() {
	round := n.nextProductionRound()
	if n.storm.calm || !n.canProduceVertex(round) {
		n.lastRebroadcast = time.Time{} // the throttle reads the clock, which a run has none of
		for _, leaf := range n.frontierLeafToRebroadcast() {
			n.storm.broadcast(n, leaf)
		}
		return
	}

	b := buildVertexOver(n.storm.t, n.self, round, n.parentLinks(round))
	if !n.addOwnVertex(b.data, round) {
		n.storm.t.Fatalf("an honest node refuses its own vertex of round %d", round)
	}
	n.lastProducedRound.Store(round)
	n.updateRound(round + 1)

	n.storm.signed[round] = append(n.storm.signed[round], b)
	n.storm.frontier = max(n.storm.frontier, round)
	n.storm.broadcast(n, b.data)
}

// parentLinks returns the parents production would name at the round.
func (n *stormNode) parentLinks(round uint64) []parentLink {
	parents := n.collectParents(round)
	slices.SortFunc(parents, func(a, b Hash) int { return bytes.Compare(a[:], b[:]) })

	links := make([]parentLink, len(parents))
	for i, hash := range parents {
		links[i] = parentLink{hash: hash, producer: extractProducer(n.store.get(hash))}
	}

	return links
}

// FetchVertices sends requests in the order given while there is room for them.
func (n *stormNode) FetchVertices(hashes []Hash) {
	for _, hash := range hashes {
		if len(n.asking) == busyFetcherPlaces {
			return
		}
		if n.asking[hash] {
			continue
		}

		n.asking[hash] = true
		n.storm.faulty.noteRequest(hash)
		n.request(func() { delete(n.asking, hash) }, func(peer *stormNode) [][]byte {
			if data := peer.store.getRaw(hash); data != nil {
				return [][]byte{data}
			}
			return nil
		})
	}
}

// FetchRange sends one request for a span of rounds at a time.
func (n *stormNode) FetchRange(from, to uint64) {
	if n.spanning {
		return
	}

	n.spanning = true
	n.storm.witnessed[spanAsked]++
	n.request(func() { n.spanning = false }, func(peer *stormNode) [][]byte {
		return peer.store.rawRange(from, to, MaxRangeVertices)
	})
}

// request asks the other nodes in turn, in any order, until one has something to answer.
// A lost request gives its place back after the timeout.
func (n *stormNode) request(done func(), answer func(peer *stormNode) [][]byte) {
	s := n.storm
	if s.rng.Intn(5) == 0 {
		s.later(stormTimeout, done)
		return
	}

	order := s.rng.Perm(len(s.nodes))
	s.later(1+s.rng.Intn(4), func() {
		done()
		for _, i := range order {
			peer := s.nodes[i]
			if peer == n || peer.away || n.away {
				continue
			}
			if vertices := answer(peer); len(vertices) > 0 {
				for _, data := range vertices {
					n.AddVertex(data)
				}
				return
			}
		}
	})
}
