package consensus

// maxVertexParents bounds how many parents one vertex names. A vertex over it is refused
// for good, so production obeys it too. Without a bound, one validator could make every
// node fetch and store as many foreign vertices as it cares to name in a single vertex.
//
// It must stay above the largest committee the network is sized for, or a vertex could not
// cite every member of the round below, and must not exceed maxPendingShareNames, or a share
// could not hold the names one waiting vertex makes.
const maxVertexParents = 8 << 10

// parentRank orders the parents a vertex may name when more are stored than it can carry.
// The lowest ranks are kept first.
type parentRank int

const (
	ownParent        parentRank = iota // ownParent: the node's own vertex, which ties its chain together
	holderParent                       // holderParent: one vertex per member of the round's committee, whose stake the quorum counts
	registeredParent                   // registeredParent: one vertex per registered validator outside that committee
	strangerParent                     // strangerParent: one vertex per producer this node does not know
	extraParent                        // extraParent: any further vertex of a producer already named
	parentRanks                        // parentRanks is how many ranks there are
)

// collectParents gathers the parents a vertex at round may reference: the
// previous round's vertices, minus the ones whose anchored index root this node
// has proved wrong (referenceableParents, the production stage of anchor
// enforcement).
// During sync mode, only includes vertices from trusted producers (from snapshot)
// to avoid referencing vertices that other nodes may not have.
// During transition, references every parent the limit allows, to form cross-references
// immediately.
func (d *DAG) collectParents(round uint64) []Hash {
	if round == 0 {
		return nil
	}

	candidates := d.store.getByRound(round - 1)

	// Check if we need to filter parents (sync mode only)
	d.syncModeMu.Lock()
	syncActive := d.syncModeActive
	trusted := d.trustedProducers
	d.syncModeMu.Unlock()

	// Sync mode: the first vertex after importing a snapshot references only
	// producers the snapshot vouches for. Normal mode and the transition window
	// keep every candidate: whatever this node stored, every other can store as well,
	// so cross-references are safe and converge the network faster.
	if syncActive {
		candidates = d.trustedParents(candidates, trusted)
	}

	return d.chooseParents(round-1, d.referenceableParents(candidates), maxVertexParents)
}

// trustedParents keeps the candidates produced by a validator the imported
// snapshot vouches for.
func (d *DAG) trustedParents(candidates []Hash, trusted map[Hash]bool) []Hash {
	kept := make([]Hash, 0, len(candidates))

	for _, h := range candidates {
		v := d.store.get(h)
		if v == nil {
			continue
		}

		if trusted != nil && trusted[extractProducer(v)] {
			kept = append(kept, h)
		}
	}

	return kept
}

// chooseParents returns the candidates of a round a vertex names, at most limit of them.
// Under the limit it names them all, in the order given. Over it, whatever a faulty
// validator signed twice yields to the vertices that carry the quorum and the votes, so no
// flood can push an honest member out.
func (d *DAG) chooseParents(round uint64, candidates []Hash, limit int) []Hash {
	if len(candidates) <= limit {
		return candidates
	}

	holders, _ := d.HoldersForEpoch(d.commitEpochForRound(round))
	named := make(map[Hash]bool)

	var ranked [parentRanks][]Hash
	for _, hash := range candidates {
		producer := d.store.producerAt(round, hash)
		rank := d.rankParent(producer, holders, named[producer])
		ranked[rank] = append(ranked[rank], hash)
		named[producer] = true
	}

	chosen := make([]Hash, 0, len(candidates))
	for _, hashes := range ranked {
		chosen = append(chosen, hashes...)
	}

	return chosen[:limit]
}

// rankParent ranks a vertex by its producer. The committee is the round's frozen one, the
// same the commit rule weighs that round with: the live set could already miss a member
// whose stake still counts there.
func (d *DAG) rankParent(producer Hash, holders *ValidatorSet, named bool) parentRank {
	switch {
	case named:
		return extraParent
	case producer == d.pubKey:
		return ownParent
	case holders != nil && holders.Contains(producer):
		return holderParent
	case d.validators.Contains(producer):
		return registeredParent
	default:
		return strangerParent
	}
}
