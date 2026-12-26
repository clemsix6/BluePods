package consensus

import (
	"bytes"
	"maps"
	"slices"

	"github.com/zeebo/blake3"

	"BluePods/internal/types"
)

// history returns every vertex an honest vertex reaches, with its round. Hostile vertices
// that nobody honest cites are not part of it.
func (s *ingressStorm) history() map[Hash]uint64 {
	reached := make(map[Hash]uint64)
	var open []vertexRef
	for round, vertices := range s.signed {
		for _, b := range vertices {
			open = append(open, vertexRef{hash: b.hash, round: round})
		}
	}

	for len(open) > 0 {
		ref := open[len(open)-1]
		open = open[:len(open)-1]
		if _, seen := reached[ref.hash]; seen {
			continue
		}

		reached[ref.hash] = ref.round
		if data := s.anyCopy(ref.hash); data != nil {
			open = append(open, parentRefs(types.GetRootAsVertex(data, 0), ref.round)...)
		}
	}

	return reached
}

// anyCopy returns the vertex as the first node that holds it stored it.
func (s *ingressStorm) anyCopy(hash Hash) []byte {
	for _, node := range s.nodes {
		if data := node.store.getRaw(hash); data != nil {
			return data
		}
	}

	return nil
}

// missingHistory counts the vertices of the honest history that some honest node does not
// hold in the producer's own bytes, and returns the lowest round of one.
func (s *ingressStorm) missingHistory() (missing int, lowest uint64) {
	for hash, round := range s.history() {
		if s.heldByAll(hash) {
			continue
		}
		if missing == 0 || round < lowest {
			lowest = round
		}
		missing++
	}

	return missing, lowest
}

// heldByAll reports whether every honest node stores the vertex as its producer wrote it.
func (s *ingressStorm) heldByAll(hash Hash) bool {
	data := s.anyCopy(hash)
	if data == nil {
		return false
	}
	genuine := canonicalVertex(types.GetRootAsVertex(data, 0))

	return !slices.ContainsFunc(s.nodes, func(node *stormNode) bool {
		return !bytes.Equal(node.store.getRaw(hash), genuine)
	})
}

// uncitedApart counts the vertices that some honest nodes store and others do not, all of
// them outside the honest history once the storm has settled.
func (s *ingressStorm) uncitedApart() int {
	holders := make(map[Hash]int)
	for _, node := range s.nodes {
		for hash := range node.storedFrom(0) {
			holders[hash]++
		}
	}
	maps.DeleteFunc(holders, func(_ Hash, count int) bool { return count == len(s.nodes) })

	return len(holders)
}

// outcomes adds to the tally what the attacks achieved in this run.
func (s *ingressStorm) outcomes(tally map[string]int) {
	for effect, times := range s.witnessed {
		tally[effect] += times
	}

	reached := s.history()
	for attack, hashes := range s.faulty.attacks {
		for _, hash := range hashes {
			if _, cited := reached[hash]; cited {
				tally[attack]++
			}
		}
	}

	for _, node := range s.nodes {
		waiting := 0
		for _, entry := range node.pendingVertices {
			if entry.producer == s.faulty.key.pubKey {
				waiting++
			}
		}
		if waiting >= maxPendingShareEntries {
			tally[shareFilled]++
		}
	}
}

// fingerprint identifies what each node stores, node by node.
func (s *ingressStorm) fingerprint() []Hash {
	prints := make([]Hash, len(s.nodes))
	for i, node := range s.nodes {
		hashes := slices.SortedFunc(maps.Keys(node.storedFrom(0)), func(a, b Hash) int { return bytes.Compare(a[:], b[:]) })
		hasher := blake3.New()
		for _, hash := range hashes {
			hasher.Write(hash[:])
			hasher.Write(node.store.getRaw(hash))
		}
		prints[i] = hashFrom(hasher.Sum(nil))
	}

	return prints
}
