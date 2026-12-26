package recent

import "BluePods/internal/consensus"

// signer is what the window knows of a producer, as long as a round held has a vertex of it.
type signer struct {
	key    consensus.Hash // key is its key, the copy its vertices point to; it is never written again
	last   uint64         // last is the highest round it signed
	signed uint32         // signed is the number of rounds held it signed
}

// Presence returns the last round a producer signed and how many it signed, over the rounds held.
func (w *Window) Presence(producer consensus.Hash) (last uint64, signed uint32) {
	w.mu.RLock()
	defer w.mu.RUnlock()

	s := w.signers[producer]
	if s == nil {
		return 0, 0
	}

	return s.last, s.signed
}

// sign counts a vertex of a producer, whose only copy of the key it returns. A round counts
// once, with its first vertex.
func (w *Window) sign(producer consensus.Hash, round uint64, twin bool) *consensus.Hash {
	s := w.signers[producer]
	if s == nil {
		s = &signer{key: producer}
		w.signers[producer] = s
	}

	if !twin {
		s.last = max(s.last, round)
		s.signed++
	}

	return &s.key
}

// dropVertices takes a dropped round off its producers, and forgets those left without any.
func (w *Window) dropVertices(entry *roundEntry) {
	for i := range entry.Vertices {
		w.visited++

		v := &entry.Vertices[i]
		if v.twin {
			continue
		}

		s := w.signers[*v.Producer]
		s.signed--
		if s.signed == 0 {
			delete(w.signers, s.key)
		}
	}
}
