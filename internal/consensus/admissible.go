package consensus

import "BluePods/internal/types"

// admissibility is the standing of a vertex in the strict commit rule. Only an
// admissible vertex counts in any role: candidate, vote, non-vote, certificate or
// resolving anchor.
type admissibility int

const (
	notYetAdmissible admissibility = iota // notYetAdmissible: the vertex, one of its parents or the weights are missing; the caller waits and never reads it as a refusal
	thin                                  // thin: every parent is held and they fall short of the stake quorum, on every node
	admissible                            // admissible: the parents of the round just below carry the stake quorum
)

// vertexAdmissibility decides whether a vertex rests on a stake quorum of the round
// just below it. Every listed parent must be held first, even one the quorum could
// do without: the verdict then depends on the vertex, on its parents' bytes, which
// their hashes fix, and on the committee of the parents' round, so two nodes
// holding them under the same epoch state always agree. It reads the vertex's own
// parents and nothing deeper: a thin parent still carries its producer's stake.
func (d *DAG) vertexAdmissibility(hash Hash) admissibility {
	vertex := d.store.get(hash)
	if vertex == nil {
		return notYetAdmissible
	}

	round := vertex.Round()
	if round == 0 {
		return admissible
	}

	producers, complete := d.parentProducers(vertex, round-1)
	if !complete {
		return notYetAdmissible
	}

	set, ok := d.HoldersForEpoch(d.commitEpochForRound(round - 1))
	if !ok {
		return notYetAdmissible
	}

	if !quorumReached(d.cappedStakeOf(set, producers)) {
		return thin
	}

	return admissible
}

// parentProducers returns the distinct producers of the vertex's parents that sit
// at the given round. Round and producer are read from the stored parents, never
// from the links, whose producer field is only a claim by the vertex's author. The
// bool is false when any listed parent is absent, whatever round it would sit at.
func (d *DAG) parentProducers(vertex *types.Vertex, round uint64) (map[Hash]bool, bool) {
	producers := make(map[Hash]bool)

	for _, hash := range appendParentHashes(nil, vertex) {
		parent := d.store.get(hash)
		if parent == nil {
			return nil, false
		}

		if parent.Round() == round {
			producers[extractProducer(parent)] = true
		}
	}

	return producers, true
}

// decisionPass is the evaluation context of one decision of the commit cursor's
// round. It answers one vertex the same way throughout the decision, even when a
// parent arrives while the decision runs. It must not outlive that decision: a
// parent that arrives and an epoch transition both change what the next one reads.
type decisionPass struct {
	dag      *DAG                   // dag is the node whose store and committee snapshots the pass reads
	verdicts map[Hash]admissibility // verdicts memoizes the admissibility of each vertex already read
}

// newDecisionPass opens an evaluation context with nothing carried over from any
// earlier decision.
func newDecisionPass(d *DAG) *decisionPass {
	return &decisionPass{dag: d, verdicts: make(map[Hash]admissibility)}
}

// status returns the vertex's admissibility for this decision. All three verdicts
// reach the caller, because a vertex still incomplete calls for a wait where a thin
// one is settled.
func (p *decisionPass) status(hash Hash) admissibility {
	if verdict, ok := p.verdicts[hash]; ok {
		return verdict
	}

	verdict := p.dag.vertexAdmissibility(hash)
	p.verdicts[hash] = verdict

	return verdict
}
