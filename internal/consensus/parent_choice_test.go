package consensus

import (
	"slices"
	"testing"

	"BluePods/internal/types"
)

// parentRound is a round of stored vertices a node has to choose its parents from.
type parentRound struct {
	dag        *DAG            // dag is the node that chooses, itself the first member of the committee
	arrived    []Hash          // arrived holds the round's vertices in their order of arrival
	flood      []Hash          // flood holds the vertices the last member signed for that one round
	holders    []Hash          // holders holds the vertex of every other member, the node's own first
	registered Hash            // registered is the vertex of a validator outside the committee
	strangers  []Hash          // strangers holds the vertices of producers the node does not know
	members    []testValidator // members is the committee
}

// newParentRound stores a round in which the last member of a committee of four signed
// flood vertices, all of which arrived before anyone else's.
func newParentRound(t *testing.T, flood int) *parentRound {
	t.Helper()

	members, _ := newTestValidatorSet(4)
	registered := newTestValidator()
	r := &parentRound{dag: newIngressNode(t, members).DAG, members: members}
	r.dag.validators.Add(registered.pubKey, "", [48]byte{})

	for i := range flood {
		r.flood = append(r.flood, r.arrive(t, members[3], uint64(i)))
	}
	for range 2 {
		r.strangers = append(r.strangers, r.arrive(t, newTestValidator(), 0))
	}
	r.registered = r.arrive(t, registered, 0)
	for _, v := range []testValidator{members[2], members[1], members[0]} {
		r.holders = append(r.holders, r.arrive(t, v, 0))
	}
	slices.Reverse(r.holders)

	return r
}

// arrive stores a vertex of round zero, made distinct by its epoch.
func (r *parentRound) arrive(t *testing.T, v testValidator, epoch uint64) Hash {
	t.Helper()

	data := buildTestVertexWithParentLinks(t, v, 0, epoch, nil)
	hash := vertexHashOf(data)
	r.dag.store.add(data, hash, 0, v.pubKey)
	r.arrived = append(r.arrived, hash)

	return hash
}

// TestChooseParents_KeepsTheQuorumFirst gives one validator more vertices in a round than
// a vertex may name. Whatever room is left goes to the node's own vertex, then the
// committee, then the other registered validators, then strangers, and only then to the
// flood.
func TestChooseParents_KeepsTheQuorumFirst(t *testing.T) {
	r := newParentRound(t, 6)
	committee := append(slices.Clone(r.holders), r.flood[0])

	for name, c := range map[string]struct {
		limit int    // limit is how many parents a vertex may name
		want  []Hash // want holds the vertices that must be named
	}{
		"room for one":               {limit: 1, want: r.holders[:1]},
		"room for the committee":     {limit: 4, want: committee},
		"room for one more":          {limit: 5, want: append(slices.Clone(committee), r.registered)},
		"room for every producer":    {limit: 7, want: append(append(slices.Clone(committee), r.registered), r.strangers...)},
		"room for some of the flood": {limit: 9, want: append(append(append(slices.Clone(committee), r.registered), r.strangers...), r.flood[1:3]...)},
	} {
		t.Run(name, func(t *testing.T) {
			chosen := r.dag.chooseParents(0, r.arrived, c.limit)

			if len(chosen) != c.limit {
				t.Errorf("%d parents, want %d", len(chosen), c.limit)
			}
			for i, hash := range c.want {
				if !slices.Contains(chosen, hash) {
					t.Errorf("vertex %d of the %d that must be named is missing", i, len(c.want))
				}
			}
		})
	}
}

// TestChooseParents_CommitteeIsTheFrozenOne removes a member from the live set only. Its
// stake still counts in the round, so its vertex keeps its place.
func TestChooseParents_CommitteeIsTheFrozenOne(t *testing.T) {
	r := newParentRound(t, 6)
	r.dag.validators.Remove(r.members[2].pubKey)

	if chosen := r.dag.chooseParents(0, r.arrived, 4); !slices.Contains(chosen, r.holders[2]) {
		t.Error("a member of the round's committee was pushed out once it left the live set")
	}
}

// TestChooseParents_UnderTheLimitNamesAll checks that nothing is dropped nor reordered as
// long as every vertex fits, double signatures included.
func TestChooseParents_UnderTheLimitNamesAll(t *testing.T) {
	r := newParentRound(t, 6)

	for _, limit := range []int{len(r.arrived), len(r.arrived) + 1} {
		if chosen := r.dag.chooseParents(0, r.arrived, limit); !slices.Equal(chosen, r.arrived) {
			t.Errorf("limit %d: %d vertices named, want the %d that arrived in the same order", limit, len(chosen), len(r.arrived))
		}
	}
}

// TestProduction_FloodCannotHideTheCommittee has one validator sign more vertices for a
// round than a vertex may name. The vertex produced over them must be one every node
// accepts, and must still rest on the whole committee.
func TestProduction_FloodCannotHideTheCommittee(t *testing.T) {
	r := newParentRound(t, maxVertexParents)
	r.dag.listenerMode = false
	r.dag.round.Store(1)

	produced := r.dag.produceVertex()
	if len(produced) != 1 {
		t.Fatal("the node produced nothing over a flooded round")
	}

	vertex := types.GetRootAsVertex(produced[0], 0)
	if got := vertex.ParentsLength(); got > maxVertexParents {
		t.Errorf("%d parents, at most %d", got, maxVertexParents)
	}
	named := appendParentHashes(nil, vertex)
	for i, hash := range r.holders {
		if !slices.Contains(named, hash) {
			t.Errorf("the vertex of member %d is not named", i)
		}
	}
	if status := r.dag.vertexAdmissibility(vertexHashOf(produced[0])); status != admissible {
		t.Errorf("the vertex's standing in the commit rule is %d, want %d", status, admissible)
	}
}

// TestParentLimit_AtIngress sends vertices at the limit and just over it, from a validator
// and from a stranger. At the limit a vertex waits for its parents; over it, it is refused
// for good, and waits for nothing.
func TestParentLimit_AtIngress(t *testing.T) {
	members, _ := newTestValidatorSet(4)

	links := make([]parentLink, maxVertexParents+1)
	for i := range links {
		links[i] = parentLink{hash: Hash{1, byte(i), byte(i >> 8)}, producer: members[1].pubKey}
	}

	for name, producer := range map[string]testValidator{"validator": members[2], "stranger": newTestValidator()} {
		t.Run(name, func(t *testing.T) {
			dag := newIngressNode(t, members).DAG

			over := buildVertexOver(t, producer, 1, links)
			dag.AddVertex(over.data)
			if _, waiting := dag.pendingVertices[over.hash]; waiting {
				t.Error("a vertex over the limit was set aside")
			}
			err := dag.validateVertex(types.GetRootAsVertex(over.data, 0), over.data)
			if reason := classifyRejection(err); reason != "too_many_parents" {
				t.Errorf("refused with %q, want too_many_parents", reason)
			}

			at := buildVertexOver(t, producer, 1, links[:maxVertexParents])
			dag.AddVertex(at.data)
			if _, waiting := dag.pendingVertices[at.hash]; !waiting {
				t.Error("a vertex at the limit was not set aside to wait for its parents")
			}
		})
	}
}

// TestParentLimit_FitsTheNamesOfAShare pins the bound the pending buffer relies on.
func TestParentLimit_FitsTheNamesOfAShare(t *testing.T) {
	if maxVertexParents > maxPendingShareNames {
		t.Errorf("a vertex names %d parents, a share holds %d names", maxVertexParents, maxPendingShareNames)
	}
}
