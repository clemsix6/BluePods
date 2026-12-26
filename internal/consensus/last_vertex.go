package consensus

// LastVertexOf returns the raw bytes of the last vertex this node holds from a producer,
// or nil when it holds none. When the producer signed several at that round, any of them
// answers: each shows that it signed there.
func (d *DAG) LastVertexOf(producer Hash) []byte {
	round, ok := d.store.lastRoundOf(producer)
	if !ok {
		return nil
	}

	hashes, ok := d.store.getByRoundProducer(round, producer)
	if !ok {
		return nil
	}

	return d.store.getRaw(hashes[0])
}

// LowestRound returns the round this node's history goes back to. held is false when it
// holds no vertex at all. Below that round, holding nothing from a producer says nothing
// about what it signed.
func (d *DAG) LowestRound() (round uint64, held bool) {
	return d.store.lowestRound()
}

// lowestRound returns the lowest round that holds a vertex, or the first one above the
// commit floor when a snapshot set it. A vertex received since from under the floor
// brings nothing of what was signed around it. held is false in an empty store, which
// round 0 alone would not tell.
func (s *store) lowestRound() (round uint64, held bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	if len(s.rounds) == 0 {
		return 0, false
	}

	if s.commitFloorSet {
		return max(s.rounds[0], s.commitFloor+1), true
	}

	return s.rounds[0], true
}
