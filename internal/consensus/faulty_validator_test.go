package consensus

import "slices"

// faultyValidator is the one faulty committee member. It hears every honest vertex at
// once, and runs every attack in the same run.
type faultyValidator struct {
	*ingressStorm
	scale    stormScale        // scale sizes the flood and the noise
	key      testValidator     // key signs its vertices
	round    uint64            // round is the next round it signs
	last     builtVertex       // last is its latest vertex every honest node can store
	floodAt  uint64            // floodAt is the round it signs most often
	noiseAt  uint64            // noiseAt is when it fills its own pending share
	own      *hiddenChain      // own is a chain of its own vertices
	strange  *hiddenChain      // strange is a stranger's chain, which one of its vertices names
	invented map[Hash]bool     // invented holds the parents that do not exist, noise left out
	attacks  map[string][]Hash // attacks holds the vertices of each attack an honest vertex may reach
}

// hiddenChain is a chain signed round after round and shown to a single node at the end.
type hiddenChain struct {
	attack   string        // attack is what it is recorded under
	key      testValidator // key signs the chain
	from, to uint64        // from and to are its first and last rounds
	links    []builtVertex // links holds what is signed so far
}

const (
	attackStart = 3 // attackStart is the first round it attacks, once every node has a round of its own to continue from

	// The attacks whose vertices honest nodes end up citing.
	signedTwice  = "a vertex among several of its round was cited"
	withheld     = "the withheld chain was cited"
	foreign      = "the stranger's chain was cited"
	unknownThere = "a vertex reached a node that did not know its producer, and was cited"

	// The other effects, noted when they happen.
	inventedAsked = "an invented parent was waited for and asked for"
	copyFirst     = "an altered copy came before the vertex"
	shareFilled   = "the noise filled a pending share"
	spanAsked     = "a node asked for a span of rounds"
)

// newFaultyValidator draws the rounds of each attack.
func newFaultyValidator(s *ingressStorm, scale stormScale) *faultyValidator {
	round := func(from, span int) uint64 { return uint64(from + s.rng.Intn(span)) }
	hidden, strange := round(attackStart+1, 8), round(attackStart+1, 8)
	key := s.committee[len(s.committee)-1]

	return &faultyValidator{
		ingressStorm: s,
		scale:        scale,
		key:          key,
		round:        1,
		floodAt:      round(attackStart+1, 16),
		noiseAt:      round(attackStart, 8),
		own:          &hiddenChain{attack: withheld, key: key, from: hidden, to: hidden + round(4, 10)},
		strange:      &hiddenChain{attack: foreign, key: s.newValidator(), from: strange, to: strange + round(4, 10)},
		invented:     make(map[Hash]bool),
		attacks:      make(map[string][]Hash),
	}
}

// attack signs every round the honest nodes have reached.
func (f *faultyValidator) attack() {
	for ; f.round <= f.frontier; f.round++ {
		below := f.links(f.round - 1)
		if f.round >= attackStart {
			f.inventParents(below)
			f.signManyTimes(below)
			f.extend(f.own, below)
			f.extend(f.strange, below)
			f.nameStrange(below)
			f.makeNoise()
		}
		f.signProperly(below)
	}
}

// show sends a vertex to one node, ahead of anything honest signed at the same time.
func (f *faultyValidator) show(node *stormNode, b builtVertex) {
	f.deliver(node, b.data, 1+f.rng.Intn(2))
}

// signProperly signs a vertex over the honest round below and its own last one, and lets
// some of the nodes have it.
func (f *faultyValidator) signProperly(below []parentLink) {
	if f.last.data != nil {
		below = append(below, f.last.link())
	}
	f.last = buildVertexOver(f.t, f.key, f.round, below)

	first := f.rng.Intn(len(f.nodes)) // at least one node has it, so that the others can ask
	for i, node := range f.nodes {
		if i == first || f.rng.Intn(3) > 0 {
			f.show(node, f.last)
		}
	}
}

// inventParents shows everyone vertices naming a parent that does not exist, attributed to
// a stranger, to a member and to a validator that some nodes have removed.
func (f *faultyValidator) inventParents(below []parentLink) {
	for i, producer := range []Hash{{0xBA, 0xD0}, f.committee[0].pubKey, f.outsiders[0].key.pubKey} {
		invented := parentLink{hash: Hash{0xAB, byte(f.round), byte(i)}, producer: producer}
		f.invented[invented.hash] = true
		b := buildVertexOver(f.t, f.key, f.round, append(slices.Clone(below), invented))
		for _, node := range f.nodes {
			f.show(node, b)
		}
	}
}

// signManyTimes signs the round again and again, each vertex for a single node. They only
// differ by the producer their last link claims, which nobody can refuse them for.
func (f *faultyValidator) signManyTimes(below []parentLink) {
	count := 2
	if f.round == f.floodAt {
		count = f.scale.flood
	}

	for i := range count {
		claim := parentLink{hash: below[0].hash, producer: Hash{0xEE, byte(i), byte(i >> 8)}}
		b := buildVertexOver(f.t, f.key, f.round, append(slices.Clone(below), claim))
		f.attacks[signedTwice] = append(f.attacks[signedTwice], b.hash)
		f.show(f.anyNode(), b)
	}
}

// extend signs the next vertex of a hidden chain. With the last one, a single node gets
// them all, just in time to cite the tip. They come from the lowest up: the noise leaves no
// room for one of the validator's own vertices to wait for another.
func (f *faultyValidator) extend(chain *hiddenChain, below []parentLink) {
	if f.round < chain.from || f.round > chain.to {
		return
	}

	parents := below[:1:1]
	if len(chain.links) > 0 {
		parents = append(parents, chain.links[len(chain.links)-1].link())
	}
	chain.links = append(chain.links, buildVertexOver(f.t, chain.key, f.round, parents))

	if f.round == chain.to {
		f.release(chain)
	}
}

// release shows a chain to a single node. The attack succeeds once its tip is cited, which
// brings every other vertex of the chain with it.
func (f *faultyValidator) release(chain *hiddenChain) {
	f.attacks[chain.attack] = []Hash{chain.links[len(chain.links)-1].hash}

	victim := f.anyNode()
	f.later(1, func() {
		for _, b := range chain.links {
			victim.AddVertex(b.data)
		}
	})
}

// nameStrange signs a vertex over the tip of the stranger's chain and shows it to all.
func (f *faultyValidator) nameStrange(below []parentLink) {
	if f.round != f.strange.to+1 {
		return
	}

	tip := f.strange.links[len(f.strange.links)-1]
	b := buildVertexOver(f.t, f.key, f.round, append(slices.Clone(below), tip.link()))
	for _, node := range f.nodes {
		f.show(node, b)
	}
}

// makeNoise fills its own pending share on every node with vertices of a low round, whose
// parents exist nowhere.
func (f *faultyValidator) makeNoise() {
	if f.round != f.noiseAt {
		return
	}

	for i := range f.scale.noise {
		absent := parentLink{hash: Hash{0xEE, byte(i), byte(i >> 8)}, producer: f.key.pubKey}
		b := buildVertexOver(f.t, f.key, 1, []parentLink{absent})
		for _, node := range f.nodes {
			f.show(node, b)
		}
	}
}

// outrun sends a node an altered copy of an honest vertex before the vertex itself.
func (f *faultyValidator) outrun(node *stormNode, genuine []byte) {
	if f.rng.Intn(2) == 0 {
		return
	}

	altered := swollenCopies[1+f.rng.Intn(len(swollenCopies)-1)].copy(genuine) // the first way is too large to repeat this often
	f.later(1, func() {
		if !node.away && !node.store.has(vertexHashOf(genuine)) {
			f.witnessed[copyFirst]++
			node.AddVertex(altered)
		}
	})
}

// noteRequest records that an honest node asked for a parent that does not exist, which it
// only does while a vertex waits for it.
func (f *faultyValidator) noteRequest(hash Hash) {
	if f.invented[hash] {
		f.witnessed[inventedAsked]++
	}
}
