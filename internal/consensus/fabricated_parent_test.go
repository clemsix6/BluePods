package consensus

import "testing"

// TestFabricatedParent_NeverHaltsTheChain has one registered validator add a link to
// a vertex that does not exist. No peer can ever serve that parent, so a node that
// stores the child hands honest producers a vertex they will cite, and no node can
// complete a causal batch that reaches it. The honest rest of the committee is a quorum
// and must keep committing, whoever the link names as the parent's producer and whether
// or not the network is still bootstrapping. A peer that never received the vertex must
// end up with the same history.
func TestFabricatedParent_NeverHaltsTheChain(t *testing.T) {
	regimes := map[string]bool{"strict": false, "bootstrap": true}
	forgers := map[string]func(*testing.T, *ingressNode, []testValidator) Hash{
		"unknown producer": func(*testing.T, *ingressNode, []testValidator) Hash { return Hash{0xBA, 0xD0} },
		"known producer":   func(_ *testing.T, _ *ingressNode, vals []testValidator) Hash { return vals[0].pubKey },
		"removed producer": func(t *testing.T, node *ingressNode, _ []testValidator) Hash { return removedMember(t, node) },
	}

	for regime, bootstrapping := range regimes {
		for name, producerOf := range forgers {
			t.Run(regime+", "+name, func(t *testing.T) {
				vals, _ := newTestValidatorSet(4)
				target, peer := newRegimeNode(t, vals, bootstrapping), newRegimeNode(t, vals, bootstrapping)

				requireChainSurvives(t, target, peer, vals, producerOf(t, target, vals))
			})
		}
	}
}

// newRegimeNode builds a node either under the strict regime or inside the bootstrap
// convergence window.
func newRegimeNode(t *testing.T, vals []testValidator, bootstrapping bool) *ingressNode {
	t.Helper()

	if !bootstrapping {
		return newIngressNode(t, vals)
	}

	node := newIngressNode(t, vals, WithMinValidators(len(vals)))
	node.enterTransition(0)

	return node
}

// removedMember registers a validator on the node, removes it as an epoch boundary
// does, and returns its key.
func removedMember(t *testing.T, node *ingressNode) Hash {
	t.Helper()

	member := newTestValidator().pubKey
	node.AddValidator(member, "", [48]byte{})
	node.pendingRemovals[member] = true
	if removed := node.applyPendingRemovals(); len(removed) != 1 {
		t.Fatal("setup: the member was not removed")
	}

	return member
}

// requireChainSurvives has the last validator send the target a vertex with an invented
// parent, lets the others produce over whatever the target stored, and requires both
// nodes to keep deciding the same rounds over the same vertices.
func requireChainSurvives(t *testing.T, target, peer *ingressNode, vals []testValidator, named Hash) {
	t.Helper()

	// The silent validator's own rounds are only passed once its silence is long enough.
	const lastRound = 2*anchorSilenceSpanRounds + 10
	malicious, honest := vals[3], vals[:3]

	for r := range uint64(lastRound + 1) {
		producers := honest
		if r < 2 {
			producers = vals
		}

		var parents []parentLink
		if r > 0 {
			parents = storedLinks(target.DAG, r-1)
		}
		if r == 2 {
			invented := parentLink{hash: Hash{0xFA, 0xCE}, producer: named}
			forged := buildVertexOver(t, malicious, r, append(parents[:len(parents):len(parents)], invented))
			forged.deliverTo(target)
			if target.store.has(forged.hash) {
				t.Errorf("stored, and so made citable, a vertex whose parent no node can ever hold")
			}
		}

		for _, v := range producers {
			buildVertexOver(t, v, r, parents).deliverTo(target, peer)
		}
		target.decide()
		peer.decide()
	}

	requireSameDecisions(t, target, peer, 0, lastRound-anchorSilenceSpanRounds-3)
	requireSameStored(t, target, peer, 0)
}
