package consensus

import (
	"math/rand"
	"slices"
	"sync"
	"testing"
	"time"
)

// livePeers answers a node over a network with a delay. As the real fetcher does, it has
// one request at a time under way for each vertex and for each span of rounds, and every
// answer comes back from its own goroutine.
type livePeers struct {
	source *DAG          // source holds what the peers have
	late   *DAG          // late is the node that asks
	delay  time.Duration // delay is how long an answer takes

	mu    sync.Mutex     // mu guards asked
	asked map[any]bool   // asked holds what is under way
	wg    sync.WaitGroup // wg counts the answers and the arrivals under way
}

// FetchVertices answers each vertex on its own.
func (p *livePeers) FetchVertices(hashes []Hash) {
	for _, hash := range hashes {
		p.answer(hash, func() [][]byte {
			if data := p.source.store.getRaw(hash); data != nil {
				return [][]byte{data}
			}
			return nil
		})
	}
}

// FetchRange answers with as much of the span as one response carries.
func (p *livePeers) FetchRange(from, to uint64) {
	p.answer([2]uint64{from, to}, func() [][]byte { return p.source.store.rawRange(from, to, MaxRangeVertices) })
}

// answer delivers what the request brings after the delay, unless it is already under way.
func (p *livePeers) answer(key any, response func() [][]byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.asked[key] {
		return
	}
	p.asked[key] = true

	p.wg.Go(func() {
		time.Sleep(p.delay)
		for _, data := range response() {
			p.late.AddVertex(data)
		}

		p.mu.Lock()
		delete(p.asked, key)
		p.mu.Unlock()
	})
}

// newShuffledNetwork is newWindowNetwork with parents listed in another order by each
// producer, as they come out of production.
func newShuffledNetwork(t *testing.T, members int, last uint64) *windowNetwork {
	t.Helper()

	rng := rand.New(rand.NewSource(1))
	vals, _ := newTestValidatorSet(members)
	net := &windowNetwork{vals: vals}

	var below []parentLink
	for round := uint64(0); round <= last; round++ {
		built := make([]builtVertex, members)
		for i, v := range vals {
			links := slices.Clone(below)
			rng.Shuffle(len(links), func(a, b int) { links[a], links[b] = links[b], links[a] })
			built[i] = buildVertexOver(t, v, round, links)
		}

		net.rounds = append(net.rounds, built)
		below = nil
		for _, b := range built {
			below = append(below, b.link())
		}
	}

	return net
}

// TestLateNode_LargeCommitteeCatchesUp starts a node a few rounds behind a large committee
// that keeps signing. Every vertex arrives on its own, at the same time as the answers to
// what the node asks for. It must draw level while the network goes on: with no attacker at
// all, a node that spends more on each arrival than the network takes to sign falls further
// behind for good.
func TestLateNode_LargeCommitteeCatchesUp(t *testing.T) {
	const (
		held    = 3                      // held is how many rounds the node starts with
		behind  = 15                     // behind is how many more the network has signed
		allowed = 24                     // allowed is how many the network signs meanwhile, at most
		pace    = 500 * time.Millisecond // pace is the time between two rounds
	)

	members := 200
	if raceDetector {
		members = 30 // the arrivals still cross each other, and the speed is not judged
	}

	net := newShuffledNetwork(t, members, held+behind+allowed)
	source, late := newIngressNode(t, net.vals).DAG, net.node(t)
	peers := &livePeers{source: source, late: late, delay: pace / 10, asked: make(map[any]bool)}
	late.SetVertexFetcher(peers)
	defer peers.wg.Wait()

	for round := range uint64(held + behind) {
		for _, b := range net.rounds[round] {
			source.store.add(b.data, b.hash, round, b.producer)
			if round < held {
				late.store.add(b.data, b.hash, round, b.producer)
			}
		}
	}

	lag := uint64(0)
	for round := uint64(held + behind); round < held+behind+allowed; round++ {
		time.Sleep(pace)
		if lag = round - late.quorumFrontier(0); lag <= 1 {
			return
		}
		for _, b := range net.rounds[round] {
			source.store.add(b.data, b.hash, round, b.producer)
			peers.wg.Go(func() { late.AddVertex(b.data) })
		}
	}

	t.Errorf("still %d rounds behind after the network signed %d more", lag, allowed)
}
