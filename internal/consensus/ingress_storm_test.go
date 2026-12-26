package consensus

import (
	"crypto/ed25519"
	"math/rand"
	"testing"
)

const (
	stormRounds   = 32   // stormRounds is the round every honest node must produce while the attacks run
	stormPatience = 2000 // stormPatience bounds the ticks a phase may take before it counts as stuck
	stormTimeout  = 6    // stormTimeout is the number of ticks before a lost request gives its place back
)

// ingressStorm is a committee with one faulty member, on a network that delays, reorders
// and loses messages. It has no clock and no goroutine: a tick delivers what is due, then
// gives each node a turn. All randomness comes from rng, so a seed replays the same run.
type ingressStorm struct {
	t         *testing.T
	rng       *rand.Rand
	committee []testValidator          // committee holds the weighted validators, the faulty one last
	nodes     []*stormNode             // nodes are the honest members
	outsiders []*stormOutsider         // outsiders are the validators some nodes know and others do not
	faulty    *faultyValidator         // faulty runs every attack
	signed    map[uint64][]builtVertex // signed holds what the honest nodes produced, by round
	frontier  uint64                   // frontier is the highest round an honest node produced
	tick      int                      // tick counts the turns
	due       map[int][]func()         // due holds what happens at each coming tick
	calm      bool                     // calm is set once the attacks stop: nobody signs and broadcasts all arrive
	witnessed map[string]int           // witnessed counts what the attacks caused on honest nodes
}

// stormScale sizes a run.
type stormScale struct {
	members int // members is the size of the committee, the faulty member included
	flood   int // flood is how many vertices the faulty member signs for one round
	noise   int // noise is how many vertices that can never complete it sends each node
}

// newIngressStorm builds the nodes and draws the whole scenario from the seed.
func newIngressStorm(t *testing.T, seed int64, scale stormScale) *ingressStorm {
	t.Helper()

	s := &ingressStorm{
		t:         t,
		rng:       rand.New(rand.NewSource(seed)),
		signed:    make(map[uint64][]builtVertex),
		due:       make(map[int][]func()),
		witnessed: make(map[string]int),
	}
	for range scale.members {
		s.committee = append(s.committee, s.newValidator())
	}

	for _, v := range s.committee[:scale.members-1] {
		s.nodes = append(s.nodes, newStormNode(s, v))
	}

	s.addOutsiders()
	s.faulty = newFaultyValidator(s, scale)

	s.isolateOne()

	return s
}

// isolateOne has one node lose touch for long enough to lack a span of rounds afterwards.
func (s *ingressStorm) isolateOne() {
	node := s.anyNode()
	from := 30 + s.rng.Intn(40)

	s.later(from, func() { node.away = true })
	s.later(from+80+s.rng.Intn(40), func() { node.away = false })
}

// newValidator draws a key from the run's own randomness, since the order of hashes, and
// with it the order of requests, depends on the keys.
func (s *ingressStorm) newValidator() testValidator {
	seed := make([]byte, ed25519.SeedSize)
	s.rng.Read(seed)
	key := ed25519.NewKeyFromSeed(seed)

	return testValidator{privKey: key, pubKey: hashFrom(key.Public().(ed25519.PublicKey))}
}

// anyNode draws an honest node, one that others can reach.
func (s *ingressStorm) anyNode() *stormNode {
	for {
		if node := s.nodes[s.rng.Intn(len(s.nodes))]; !node.away {
			return node
		}
	}
}

// later schedules an action the given number of ticks ahead.
func (s *ingressStorm) later(ticks int, action func()) {
	s.due[s.tick+ticks] = append(s.due[s.tick+ticks], action)
}

// step runs one tick: what is due happens in any order, then every node has its turn.
func (s *ingressStorm) step() {
	s.tick++

	actions := s.due[s.tick]
	delete(s.due, s.tick)
	s.rng.Shuffle(len(actions), func(i, j int) { actions[i], actions[j] = actions[j], actions[i] })
	for _, action := range actions {
		action()
	}

	for _, i := range s.rng.Perm(len(s.nodes)) {
		s.nodes[i].turn()
	}

	if !s.calm {
		s.outsidersSign()
		s.faulty.attack()
	}
}

// deliver hands a vertex to a node after a delay, unless the node is out of touch then.
func (s *ingressStorm) deliver(node *stormNode, data []byte, delay int) {
	s.later(delay, func() {
		if !node.away {
			node.AddVertex(data)
		}
	})
}

// broadcast sends an honest vertex to every other node. While the attacks run some copies
// are lost, and the faulty validator gets altered ones in first.
func (s *ingressStorm) broadcast(from *stormNode, data []byte) {
	for _, node := range s.nodes {
		if node == from || from.away {
			continue
		}
		if !s.calm {
			s.faulty.outrun(node, data)
		}
		if s.calm || s.rng.Intn(6) > 0 {
			s.deliver(node, data, 2+s.rng.Intn(5))
		}
	}
}

// links names the vertices the honest nodes produced at a round.
func (s *ingressStorm) links(round uint64) []parentLink {
	var links []parentLink
	for _, b := range s.signed[round] {
		links = append(links, b.link())
	}

	return links
}

// run lets the attacks go on until every honest node has produced the last round.
func (s *ingressStorm) run() {
	for s.lowestProduced() < stormRounds {
		if s.step(); s.tick > stormPatience {
			s.t.Fatalf("honest nodes stopped producing: the slowest is at round %d, the fastest at %d", s.lowestProduced(), s.frontier)
		}
	}
}

// lowestProduced returns the last round the slowest honest node produced.
func (s *ingressStorm) lowestProduced() uint64 {
	lowest := s.frontier
	for _, node := range s.nodes {
		lowest = min(lowest, node.lastProducedRound.Load())
	}

	return lowest
}

// settle stops the faulty validator and lets the nodes answer each other until they hold
// the same honest history. Requests for invented vertices never end, so the drain ends
// when nothing honest is missing, and fails if that takes too long.
func (s *ingressStorm) settle() {
	s.calm = true
	for _, node := range s.nodes {
		node.away = false
	}

	const between = 10 // between spaces the comparisons, which read every store
	for deadline := s.tick + stormPatience; s.tick < deadline; {
		for range between {
			s.step()
		}
		if missing, _ := s.missingHistory(); missing == 0 {
			for _, node := range s.nodes {
				requireChildrenIndexed(s.t, node.DAG)
			}
			return
		}
	}

	missing, lowest := s.missingHistory()
	s.t.Fatalf("%d vertices an honest vertex reaches are missing or altered on some honest node, the lowest at round %d", missing, lowest)
}
