package consensus

import (
	"crypto/ed25519"
	"math/rand"
	"testing"
)

const ticksPerAttempt = 10 // ticksPerAttempt is how many commit checks separate two production attempts of a node

// liveNetwork runs honest validators in virtual time, all under the strict commit rule. Each
// attempts to produce at its own pace, and a vertex takes a few ticks to reach another.
type liveNetwork struct {
	t      *testing.T
	rng    *rand.Rand
	vals   []testValidator             // vals is the committee, in the order of the nodes
	nodes  []*DAG                      // nodes are the validators
	phase  []int                       // phase is when each node attempts to produce, within ticksPerAttempt
	away   map[int][][]byte            // away holds, for each node that hears and says nothing, what was sent to it
	flight map[int][]delivery          // flight holds what arrives at each coming tick
	delay  int                         // delay is how many ticks a vertex takes at most
	tick   int                         // tick counts the turns
	log    []map[uint64]anchorDecision // log is what each node decided, by round
}

// delivery is a vertex about to reach a node.
type delivery struct {
	to   int    // to is the node it reaches
	data []byte // data is the serialized vertex
}

// newLiveNetwork draws the keys, the pace of each node and every delay from the seed. The
// attempts of a round fall close together, so that with short delays a vertex reaches the
// others before their next one.
func newLiveNetwork(t *testing.T, seed int64, size int) *liveNetwork {
	t.Helper()

	n := &liveNetwork{t: t, delay: 3, rng: rand.New(rand.NewSource(seed)), away: map[int][][]byte{}, flight: map[int][]delivery{}}
	for range size {
		seed := make([]byte, ed25519.SeedSize)
		n.rng.Read(seed)
		priv := ed25519.NewKeyFromSeed(seed)
		v := testValidator{privKey: priv}
		copy(v.pubKey[:], priv.Public().(ed25519.PublicKey))
		n.vals = append(n.vals, v)
		n.phase = append(n.phase, n.rng.Intn(ticksPerAttempt/2))
		n.log = append(n.log, map[uint64]anchorDecision{})
	}
	for _, v := range n.vals {
		n.nodes = append(n.nodes, n.newNode(v))
	}

	return n
}

// newNode builds the DAG of a validator, whose loops the network drives itself.
func (n *liveNetwork) newNode(v testValidator) *DAG {
	_, set := reuseSet(n.vals)
	dag := New(newTestStorage(n.t), set, nil, testSystemPod, 0, v.privKey, nil, WithDeferredStart(), WithMinValidators(len(n.vals)))
	setEqualStake(dag, n.vals, 25)
	dag.strictLatched = true

	return dag
}

// run lets a number of ticks go by.
func (n *liveNetwork) run(ticks int) {
	for range ticks {
		n.tick++
		for _, d := range n.flight[n.tick] {
			if kept, off := n.away[d.to]; off {
				n.away[d.to] = append(kept, d.data)
				continue
			}
			n.nodes[d.to].AddVertex(d.data)
		}
		delete(n.flight, n.tick)

		for i := range n.nodes {
			if _, off := n.away[i]; off {
				continue
			}
			if n.tick%ticksPerAttempt == n.phase[i] {
				n.produceAt(i)
			}
			n.commitAt(i)
		}
	}
}

// produceAt has a node make one attempt, and sends what comes out of it to the others.
func (n *liveNetwork) produceAt(from int) {
	n.nodes[from].processPendingVertices()
	for _, data := range n.nodes[from].produceVertex() {
		for to := range n.nodes {
			if to != from {
				at := n.tick + 1 + n.rng.Intn(n.delay)
				n.flight[at] = append(n.flight[at], delivery{to: to, data: data})
			}
		}
	}
}

// commitAt has a node decide what it can, and records each decision.
func (n *liveNetwork) commitAt(i int) {
	d := n.nodes[i]
	d.commitMu.Lock()
	defer d.commitMu.Unlock()

	for {
		round := d.lastCommitted
		status := d.anchorStatus(round)
		if !d.commitNextRound() {
			return
		}
		n.log[i][round] = status
	}
}

// leave has a node hear and say nothing from now on.
func (n *liveNetwork) leave(i int) { n.away[i] = [][]byte{} }

// comeBack hands a node all that was sent to it while it was away.
func (n *liveNetwork) comeBack(i int) {
	kept := n.away[i]
	delete(n.away, i)
	for _, data := range kept {
		n.nodes[i].AddVertex(data)
	}
}

// requireSameLog fails the test unless all the nodes decided the same thing for every round,
// and went on deciding.
func (n *liveNetwork) requireSameLog() {
	n.t.Helper()

	for i, d := range n.nodes {
		if top := d.store.highestRound(); d.lastCommitted+25 < top {
			n.t.Errorf("node %d stopped deciding at round %d, the network is at %d", i, d.lastCommitted, top)
		}
		for round, decision := range n.log[i] {
			if other, ok := n.log[0][round]; ok && other != decision {
				n.t.Errorf("round %d: node %d decided %+v, node 0 %+v", round, i, decision, other)
			}
		}
	}
}
