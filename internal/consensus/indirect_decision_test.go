package consensus

import (
	"slices"
	"testing"
)

// layFilledRounds stores a vertex of each of the given validators for every round up to the
// last one, each citing the round below.
func layFilledRounds(t *testing.T, d *DAG, vals []testValidator, last uint64) {
	t.Helper()

	var below []Hash
	for round := uint64(0); round <= last; round++ {
		var layer []Hash
		for _, v := range vals {
			layer = append(layer, addDagVertex(t, d, v, round, below))
		}
		below = layer
	}
}

// openRound is a round that not every node can settle from its votes alone, laid in the
// store of one node with every vertex signed above it.
type openRound struct {
	source     *DAG            // source holds all the vertices
	vals       []testValidator // vals are the members, the one designated in the next round first
	round      uint64          // round is the round in question
	designated Hash            // designated is its designated vertex
	late       Hash            // late is the vote that may come after everything else
}

// layOpenRound lays full rounds up to the one in question. In the round above, the members
// at the given positions omit the designated vertex. The last member's vote is the late one:
// no vertex above cites it, so a node can hold everything else without it.
func layOpenRound(t *testing.T, omitting ...int) *openRound {
	t.Helper()

	n := newLiveNetwork(t, 1, 5)
	o := &openRound{source: n.nodes[0], vals: n.vals}
	o.seat()

	layFilledRounds(t, o.source, o.vals, o.round)
	all := o.source.store.getByRound(o.round)
	producer, _ := o.source.anchorProducerFor(o.round)
	vertices, _ := o.source.store.getByRoundProducer(o.round, producer)
	o.designated = vertices[0]
	without := slices.DeleteFunc(slices.Clone(all), func(h Hash) bool { return h == o.designated })

	var below []Hash
	for i, v := range o.vals {
		parents := all
		if slices.Contains(omitting, i) {
			parents = without
		}
		below = append(below, addDagVertex(t, o.source, v, o.round+1, parents))
	}

	last := len(o.vals) - 1
	o.late, below = below[last], below[:last]
	for round := o.round + 2; round <= o.round+4; round++ {
		var layer []Hash
		for _, v := range o.vals[:last] {
			layer = append(layer, addDagVertex(t, o.source, v, round, below))
		}
		below = layer
	}

	return o
}

// seat picks a round whose designated member is not designated again in the three above,
// and orders the members so that the next designated one comes first and the last one is
// designated in none of them.
func (o *openRound) seat() {
	rank := func(v testValidator) int {
		for distance := range uint64(4) {
			if member, _ := o.source.anchorProducerFor(o.round + distance); member == v.pubKey {
				return []int{1, 0, 1, 1}[distance]
			}
		}
		return 2
	}

	for o.round = 1; ; o.round++ {
		first, _ := o.source.anchorProducerFor(o.round)
		again := slices.ContainsFunc([]uint64{1, 2, 3}, func(distance uint64) bool {
			member, _ := o.source.anchorProducerFor(o.round + distance)
			return member == first
		})
		if again {
			continue
		}

		slices.SortStableFunc(o.vals, func(a, b testValidator) int { return rank(a) - rank(b) })
		if rank(o.vals[len(o.vals)-1]) == 2 {
			return
		}
	}
}

// firstDecision hands every vertex to a new node round by round, the late vote in its turn
// or after all the others, and returns the first decision the node takes on the round. It
// fails the test if the node decides otherwise later.
func (o *openRound) firstDecision(t *testing.T, lateLast bool) anchorDecision {
	t.Helper()

	var order []Hash
	for round := uint64(0); round <= o.round+4; round++ {
		order = append(order, o.source.store.getByRound(round)...)
	}
	order = slices.DeleteFunc(order, func(h Hash) bool { return h == o.late })
	at := len(order)
	if !lateLast {
		at = slices.Index(order, o.source.store.getByRound(o.round + 1)[0])
	}
	order = slices.Insert(order, at, o.late)

	var first anchorDecision
	node := newLiveNetwork(t, 1, 5).nodes[0]
	for _, hash := range order {
		vertex := o.source.store.get(hash)
		node.store.add(o.source.store.getRaw(hash), hash, vertex.Round(), extractProducer(vertex))

		got := node.anchorStatus(o.round)
		if first.kind == anchorWait {
			first = got
		} else if got != first {
			t.Errorf("decided %+v, then %+v", first, got)
		}
	}

	return first
}

// TestIndirectDecision_SameWhateverComesFirst has two nodes receive the same vertices in two
// orders. One holds all the votes on a round before anything above them. For the other a
// vote comes last, once the anchors above are certified. Both must decide alike.
func TestIndirectDecision_SameWhateverComesFirst(t *testing.T) {
	tests := []struct {
		name     string     // name describes the votes
		omitting []int      // omitting are the members that do not cite the designated vertex
		want     anchorKind // want is the decision of both nodes
	}{
		{name: "a quorum cites the vertex, the next anchor omits it", omitting: []int{0}, want: anchorCommit},
		{name: "a quorum omits the vertex, the next anchor cites it", omitting: []int{1, 2, 3, 4}, want: anchorSkip},
		{name: "a quorum omits the vertex, another member cites it", omitting: []int{0, 2, 3, 4}, want: anchorSkip},
		{name: "no quorum, the next anchor and the late vote omit it", omitting: []int{0, 4}, want: anchorCommit},
		{name: "no quorum, the next anchor cites the vertex", omitting: []int{1, 2}, want: anchorSkip},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o := layOpenRound(t, tt.omitting...)

			inTurn, lateLast := o.firstDecision(t, false), o.firstDecision(t, true)
			if inTurn != lateLast {
				t.Errorf("decided %+v with the vote in its turn, %+v with the vote last", inTurn, lateLast)
			}
			if inTurn.kind != tt.want || tt.want == anchorCommit && inTurn.anchor != o.designated {
				t.Errorf("decided %+v, want kind %d", inTurn, tt.want)
			}
		})
	}
}

// TestLiveNetwork_SameLogWithLongDelays runs validators whose vertices take up to a whole
// round to reach the others, one of them cut off three times. All must decide every round
// alike and go on.
func TestLiveNetwork_SameLogWithLongDelays(t *testing.T) {
	// Draws in which some nodes contradict the others when the anchor of the next round
	// settles a round.
	for _, seed := range []int64{25, 187, 228, 229, 345, 358} {
		n := newLiveNetwork(t, seed, 5)
		n.delay = ticksPerAttempt

		n.run(10 * ticksPerAttempt)
		for range 3 {
			n.leave(0)
			n.run(3 * ticksPerAttempt)
			n.comeBack(0)
			n.run(6 * ticksPerAttempt)
		}
		n.run(30 * ticksPerAttempt)

		n.requireSameLog()
	}
}
