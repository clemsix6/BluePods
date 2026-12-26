package consensus

import "testing"

// TestQuorumFrontier_CountsStakeOnly checks what lets a round count as filled: the stake
// that signed it, not the number of vertices in it.
func TestQuorumFrontier_CountsStakeOnly(t *testing.T) {
	const filled = 5

	net := newWindowNetwork(t, 4, filled)
	stranger := newTestValidator()
	below := []parentLink{net.rounds[filled][0].link(), net.rounds[filled][1].link(), net.rounds[filled][2].link()}

	honest := func(n int) []builtVertex {
		round := make([]builtVertex, n)
		for i := range round {
			round[i] = buildVertexOver(t, net.vals[i], filled+1, below)
		}
		return round
	}
	twice := buildVertexOver(t, net.vals[0], filled+1, below[:2])

	for name, c := range map[string]struct {
		round []builtVertex // round holds the vertices stored above the filled rounds
		want  uint64        // want is the frontier
	}{
		"nothing above":                    {round: nil, want: filled + 1},
		"half of the stake":                {round: honest(2), want: filled + 1},
		"a stake quorum":                   {round: honest(3), want: filled + 2},
		"one member signing twice":         {round: append(honest(2), twice), want: filled + 1},
		"a producer outside the committee": {round: append(honest(2), buildVertexOver(t, stranger, filled+1, below)), want: filled + 1},
	} {
		t.Run(name, func(t *testing.T) {
			dag := newIngressNode(t, net.vals).DAG
			net.store(dag, 0, filled)
			for _, b := range c.round {
				dag.store.add(b.data, b.hash, filled+1, b.producer)
			}

			if got := dag.quorumFrontier(2); got != c.want {
				t.Errorf("frontier at round %d, want %d", got, c.want)
			}
		})
	}
}

// TestQuorumFrontier_StopsAtAHole checks that a round left without a quorum stops the
// frontier even when the rounds above it are filled, and that a frontier read from above the
// hole does not see it.
func TestQuorumFrontier_StopsAtAHole(t *testing.T) {
	const hole, last = 4, 9

	net := newWindowNetwork(t, 4, last)
	dag := newIngressNode(t, net.vals).DAG
	for r := uint64(0); r <= last; r++ {
		for i, b := range net.rounds[r] {
			if r != hole || i == 0 {
				dag.store.add(b.data, b.hash, r, b.producer)
			}
		}
	}

	if got := dag.quorumFrontier(0); got != hole {
		t.Errorf("frontier from the origin at round %d, want the hole at %d", got, hole)
	}
	if got := dag.quorumFrontier(hole + 1); got != last+1 {
		t.Errorf("frontier from above the hole at round %d, want %d", got, last+1)
	}
}

// TestQuorumFrontier_UnresolvedCommitteeLacksAQuorum stores full rounds over three epochs.
// The next epoch is weighed with the running committee; the one after has none to weigh it.
func TestQuorumFrontier_UnresolvedCommitteeLacksAQuorum(t *testing.T) {
	const length = 5

	net := newWindowNetwork(t, 4, 3*length)
	dag := newIngressNode(t, net.vals).DAG
	net.store(dag, 0, 3*length)
	dag.epochLength = length

	if got, want := dag.quorumFrontier(0), uint64(2*length+1); got != want {
		t.Errorf("frontier at round %d, want the first round of the unresolved epoch, %d", got, want)
	}
}
