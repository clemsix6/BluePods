package recent

import "BluePods/internal/consensus"

// signer is what the window knows of a producer, as long as a round held has a vertex of it.
type signer struct {
	key    consensus.Hash // key is its key, the copy its vertices point to; it is never written again
	held   uint32         // held is the number of rounds held with a vertex of it, decided or not
	first  uint64         // first is the first decided round it signed since it last had none in the window
	last   uint64         // last is the last decided round it signed
	signed uint32         // signed is the number of decided rounds held it signed
}

// Presence says how present a producer was over the decided rounds held.
type Presence struct {
	First  uint64 // First is the later of the window's start and the first round it signed there, 0 when it signed none
	Last   uint64 // Last is the last of those rounds it signed
	Signed uint32 // Signed is the number of those rounds it signed
}

// Presence returns how present a producer was.
func (w *Window) Presence(producer consensus.Hash) Presence {
	w.mu.RLock()
	defer w.mu.RUnlock()

	s := w.signers[producer]
	if s == nil || s.signed == 0 {
		return Presence{}
	}

	return Presence{First: max(w.start, s.first), Last: s.last, Signed: s.signed}
}

// sign notes that a producer signed a round, and returns the only copy of its key. The round
// counts once, with the first vertex of the producer.
func (w *Window) sign(producer consensus.Hash, entry *roundEntry, twin bool) *consensus.Hash {
	s := w.signers[producer]
	if s == nil {
		s = &signer{key: producer}
		w.signers[producer] = s
	}

	if !twin {
		s.held++
		if entry.State != RoundOpen {
			s.count(entry.Number)
		}
	}

	return &s.key
}

// countSigners counts a round just decided for the producers of the vertices it already has.
func (w *Window) countSigners(entry *roundEntry) {
	for i := range entry.Vertices {
		if v := &entry.Vertices[i]; !v.twin {
			w.signers[*v.Producer].count(entry.Number)
		}
	}
}

// count counts one more decided round signed.
func (s *signer) count(round uint64) {
	if s.signed == 0 {
		s.first, s.last = round, round
	}

	s.first, s.last = min(s.first, round), max(s.last, round)
	s.signed++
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
		if entry.State != RoundOpen {
			s.signed--
		}

		if s.held--; s.held == 0 {
			delete(w.signers, s.key)
		}
	}
}
