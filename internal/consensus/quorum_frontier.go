package consensus

// quorumFrontier returns the first round at or above the given one whose stored vertices
// lack the stake quorum. It is as far as this node's DAG can be decided or built upon, and
// one validator cannot move it: a round counts by the stake that signed it, never by its
// number. A round whose committee is still unresolved lacks a quorum, because nothing can
// weigh it.
func (d *DAG) quorumFrontier(from uint64) uint64 {
	round := from
	for d.holdsStakeQuorum(round) {
		round++
	}

	return round
}

// holdsStakeQuorum reports whether the vertices stored at a round were signed by a stake
// quorum of that round's committee.
func (d *DAG) holdsStakeQuorum(round uint64) bool {
	set, ok := d.HoldersForEpoch(d.commitEpochForRound(round))
	if !ok {
		return false
	}

	return quorumReached(d.cappedStakeOf(set, d.store.producersInRange(round, round)))
}
