package consensus

// stormOutsider is a validator without weight that the nodes do not all know at the same
// time, as when their commits are not equally far.
type stormOutsider struct {
	key  testValidator // key signs its vertices
	next uint64        // next is the next round it signs
	last uint64        // last is the last round it signs
}

// addOutsiders adds a validator that leaves the set and one that joins it. Each node
// applies the change at its own time.
func (s *ingressStorm) addOutsiders() {
	leaving := &stormOutsider{key: s.newValidator(), next: 1, last: stormRounds / 2}
	joining := &stormOutsider{key: s.newValidator(), next: 1, last: stormRounds}
	s.outsiders = []*stormOutsider{leaving, joining}

	for _, node := range s.nodes {
		node.AddValidator(leaving.key.pubKey, "", [48]byte{})
		s.later(20+s.rng.Intn(100), func() {
			node.validators.Remove(leaving.key.pubKey)
			node.refreshPendingShares()
		})
		s.later(1+s.rng.Intn(100), func() { node.AddValidator(joining.key.pubKey, "", [48]byte{}) })
	}
}

// outsidersSign has each outsider sign the rounds the honest nodes have reached, for some
// of the nodes.
func (s *ingressStorm) outsidersSign() {
	for _, o := range s.outsiders {
		for ; o.next <= min(o.last, s.frontier); o.next++ {
			b := buildVertexOver(s.t, o.key, o.next, s.links(o.next-1))
			for _, node := range s.nodes {
				if s.rng.Intn(2) == 0 {
					s.introduce(node, b)
				}
			}
		}
	}
}

// introduce delivers an outsider's vertex, and records it when the node does not know its
// producer at that moment.
func (s *ingressStorm) introduce(node *stormNode, b builtVertex) {
	s.later(1+s.rng.Intn(5), func() {
		if node.away {
			return
		}
		if !node.validators.Contains(b.producer) && !node.store.has(b.hash) {
			s.faulty.attacks[unknownThere] = append(s.faulty.attacks[unknownThere], b.hash)
		}
		node.AddVertex(b.data)
	})
}
