package harness

import (
	"fmt"

	"BluePods/internal/events"
)

// signedRound is one producer's turn: the one round it may sign one vertex for.
type signedRound struct {
	producer string // producer is the signing validator, as hex
	round    uint64 // round is the round the vertex belongs to
}

// checkOneVertexPerRound verifies that no validator ever signed two different
// vertices for one round. Two is equivocation: honest nodes then disregard both, so
// the validator loses its vote. Nothing else shows it, since the cluster still
// agrees. A node that crashed and forgot what it had already sent is how an honest
// one gets there, which is why the check spans every node, dead or alive, and every
// process run. The validators of liars are left out: a test has them do it on purpose.
func checkOneVertexPerRound(nodes []*Node, liars map[string]bool) error {
	signed := make(map[signedRound]string)

	for _, n := range nodes {
		if n == nil {
			continue
		}

		for _, e := range n.Journal().all() {
			turn, vertex, ok := parseSignedVertex(n, e)
			if !ok || liars[turn.producer] {
				continue
			}

			if first, seen := signed[turn]; seen && first != vertex {
				return fmt.Errorf("one vertex per round: %s signed two for round %d, %s and %s (the second seen by node %d)",
					turn.producer, turn.round, first, vertex, n.Index)
			}
			signed[turn] = vertex
		}
	}

	return nil
}

// parseSignedVertex reads the vertex an event shows signed, ok=false for every other
// event. A node does not name itself when it produces, so its own vertices are filed
// under its index: a peer that received them files them under its key, and either
// record is enough to betray a second one.
func parseSignedVertex(n *Node, e Event) (turn signedRound, vertex string, ok bool) {
	switch e.Name {
	case events.EvVertexProduced:
		turn.producer = fmt.Sprintf("node %d", n.Index)
	case events.EvVertexReceived:
		turn.producer, _ = e.Attrs["producer"].(string)
	default:
		return signedRound{}, "", false
	}

	turn.round, ok = attrUint64(e.Attrs["round"])
	vertex, _ = e.Attrs["vertex"].(string)

	return turn, vertex, ok && vertex != ""
}
