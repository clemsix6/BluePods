package consensus

import (
	"fmt"

	"BluePods/internal/types"
)

// validateProducer checks that a committee member answers for the vertex: its producer
// belongs to the validator set, or the history of one that does names it. Not knowing
// the producer is a wait and never a refusal, because the live set only tells how far
// this node has committed: a peer ahead already knows a producer that registered, and a
// peer behind still knows one that left. Whatever such a peer stored and cited is named
// by its own vertices, so every other node can store it too, however far apart their
// commits are. A vertex stored that way carries no weight of its own: every quorum reads
// stake from a committee snapshot.
//
// A node still waiting for its founding committee accepts any producer, to follow the
// chain it learns that committee from.
func (d *DAG) validateProducer(v *types.Vertex) error {
	if d.minValidators > 0 && d.validators.Len() < d.minValidators {
		return nil
	}

	producer := extractProducer(v)
	if d.validators.Contains(producer) || d.isNamed(hashFrom(v.HashBytes()), v.Round()) {
		return nil
	}

	return fmt.Errorf("unknown producer: %x", producer)
}

// worthSettingAside reports whether a vertex that cannot be stored yet is worth a place
// in the pending buffer. One at or below the commit floor of an imported snapshot is only
// worth it when it is named: nothing above the floor needs it otherwise, and its parents
// would lead this node back towards genesis. Passing on it is a local choice, never a
// refusal: the vertex is set aside when it is delivered again after a vertex or the commit
// loop named it. Runs under pendingMu.
func (d *DAG) worthSettingAside(ref vertexRef) bool {
	if _, waiting := d.pendingVertices[ref.hash]; waiting {
		return false
	}

	// Storing a vertex forgets its name, so a copy checked at that moment looks like a
	// vertex nobody names, which would wait for good.
	if d.store.has(ref.hash) {
		return false
	}

	return d.isNamedLocked(ref) || !d.store.isBelowCommitFloor(ref.round)
}
