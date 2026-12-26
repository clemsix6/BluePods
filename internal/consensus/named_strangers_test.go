package consensus

import "testing"

// TestNamedStrangers_LeaveNothingInCommittedState has one validator name the vertices of
// producers that never registered, round after round. They reach committed batches, and the
// state every node keeps and serves to joiners must not grow with them.
func TestNamedStrangers_LeaveNothingInCommittedState(t *testing.T) {
	const rounds, perRound = 12, 10

	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	for _, v := range vals {
		node.recordCommittedMember(v.pubKey, 0)
	}

	var strangers []builtVertex
	for r := range uint64(rounds + 1) {
		var honest []parentLink
		if r > 0 {
			honest = storedLinks(node.DAG, r-1)
		}

		named := honest
		for range perRound {
			if r == 0 {
				break
			}
			stranger := buildVertexOver(t, newTestValidator(), r-1, parentsUnder(node, r-1))
			stranger.deliverTo(node)
			strangers = append(strangers, stranger)
			named = append(named[:len(named):len(named)], stranger.link())
		}

		for i, v := range vals {
			if i == 3 {
				buildVertexOver(t, v, r, named).deliverTo(node)
				continue
			}
			buildVertexOver(t, v, r, honest).deliverTo(node)
		}
		node.decide()
	}

	applied, recorded, creditedRounds := 0, 0, uint64(0)
	for _, stranger := range strangers {
		if node.store.committedVertices[stranger.hash] {
			applied++
		}
		if node.producedMembers[stranger.producer] {
			recorded++
		}
		creditedRounds += node.epochRoundsProduced[0][stranger.producer]
	}
	if applied == 0 {
		t.Fatal("setup: no vertex of a stranger reached a committed batch")
	}
	if recorded > 0 || creditedRounds > 0 {
		t.Errorf("of %d producers that never registered, %d are recorded and %d rounds are credited to them", applied, recorded, creditedRounds)
	}

	for _, v := range vals {
		if !node.producedMembers[v.pubKey] || node.epochRoundsProduced[0][v.pubKey] == 0 {
			t.Error("a member that produced is missing from the committed state")
		}
	}
}

// parentsUnder returns one parent for a vertex of the round, or none at round zero.
func parentsUnder(node *ingressNode, round uint64) []parentLink {
	if round == 0 {
		return nil
	}

	return storedLinks(node.DAG, round-1)[:1]
}
