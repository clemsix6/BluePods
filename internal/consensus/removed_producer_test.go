package consensus

import "testing"

// removalEpochLength is the epoch length of the removal fixture, and so the round of
// its first boundary.
const removalEpochLength = 5

// newRemovalNode builds a node over a committee whose last member has withdrawn its
// stake and leaves at the first epoch boundary.
func newRemovalNode(t *testing.T, vals []testValidator) *ingressNode {
	t.Helper()

	leaving := vals[len(vals)-1].pubKey
	node := newIngressNode(t, vals, WithEpochLength(removalEpochLength))
	node.validators.SetSelfStake(leaving, 0)
	freezeGenesis(node.DAG)
	node.pendingRemovals[leaving] = true

	return node
}

// buildRemovalRounds builds a fully connected history up to the last round, in which the
// leaving member produces until the boundary that removes it, then once more at the late
// round. That vertex comes first in its round.
func buildRemovalRounds(t *testing.T, vals []testValidator, lateRound, last uint64) [][]builtVertex {
	t.Helper()

	staying, leaving := vals[:len(vals)-1], vals[len(vals)-1]
	var rounds [][]builtVertex
	var parents []parentLink

	for r := uint64(0); r <= last; r++ {
		producers := staying
		if r <= removalEpochLength || r == lateRound {
			producers = append([]testValidator{leaving}, staying...)
		}

		var round []builtVertex
		for _, v := range producers {
			round = append(round, buildVertexOver(t, v, r, parents))
		}

		parents = nil
		for _, b := range round {
			parents = append(parents, b.link())
		}
		rounds = append(rounds, round)
	}

	return rounds
}

// TestRemovedProducer_LateVertexDoesNotFreezeTheReceiver delivers the same history to
// two nodes, except that the removed member's last vertex reaches the second one after
// the boundary, when the live set no longer holds its producer. Everyone else cites that
// vertex, so a node that refuses it can never complete a later batch. The vertex sits
// around the boundary that removes its producer, or around the following one, and arrives
// before the vertices that name it or long after.
func TestRemovedProducer_LateVertexDoesNotFreezeTheReceiver(t *testing.T) {
	for name, lateRound := range map[string]uint64{
		"boundary that removes": removalEpochLength + 1,
		"following boundary":    2*removalEpochLength + 1,
	} {
		for order, delay := range map[string]uint64{"before its children": 0, "after its children": 5} {
			t.Run(name+", "+order, func(t *testing.T) {
				requireLateVertexHarmless(t, lateRound, delay)
			})
		}
	}
}

// requireLateVertexHarmless delivers the removed member's vertex to one node in its turn
// and to the other the given number of rounds late.
func requireLateVertexHarmless(t *testing.T, lateRound, delay uint64) {
	t.Helper()

	const last = 24
	vals, _ := newTestValidatorSet(5)
	rounds := buildRemovalRounds(t, vals, lateRound, last)
	early, late := newRemovalNode(t, vals), newRemovalNode(t, vals)
	straggler := rounds[lateRound][0]

	for r, round := range rounds {
		for _, b := range round {
			b.deliverTo(early)
			if b.hash != straggler.hash {
				b.deliverTo(late)
			}
		}
		early.decide()
		late.decide()

		if uint64(r) == lateRound+delay {
			if late.validators.Contains(straggler.producer) {
				t.Fatal("setup: the boundary did not remove the leaving member")
			}
			straggler.deliverTo(late)
			late.decide()
		}
	}

	requireSameDecisions(t, early, late, 0, last-3)
	requireSameStored(t, early, late, 0)
}
