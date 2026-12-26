package consensus

import (
	"bytes"
	"cmp"
	"slices"

	"BluePods/internal/types"
)

const (
	// maxPendingShareNames bounds how many names one share keeps on behalf of vertices
	// that left the buffer. The names of waiting vertices need no bound of their own:
	// each is a parent link, and the share already bounds the bytes that carry them. It
	// must be no smaller than the number of parents one vertex may name, or a vertex
	// dropped for lack of room could lose part of what it named.
	maxPendingShareNames = 16 << 10
)

// vertexRef is a vertex as a child names it. The round is the one the child implies,
// since a parent sits one round below. A child that is wrong about it is refused once
// the parent arrives, so it names nothing, and a lie about a round never touches the
// record an honest child made for the same hash.
type vertexRef struct {
	hash  Hash   // hash is the named vertex
	round uint64 // round is the round the named vertex must have
}

// pendingName records who names a vertex that is not stored. It outlives the vertex
// that did the naming, so a parent still in flight is recognised when it arrives.
type pendingName struct {
	holders producerSet // holders are the shares whose history names the vertex
	backed  bool        // backed marks, while unbackedNames runs, a name some waiting vertex makes
}

// isNamed reports whether the history of a known producer, or the commit loop, names
// the vertex at that round.
func (d *DAG) isNamed(hash Hash, round uint64) bool {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	return d.isNamedLocked(vertexRef{hash: hash, round: round})
}

// isNamedLocked is isNamed for a caller that holds pendingMu.
func (d *DAG) isNamedLocked(ref vertexRef) bool {
	return d.pendingShares.names[ref] != nil
}

// nameParents adds the holders to the references, leaving out what the store already has.
// A waiting vertex nobody known answered for names its own parents once it is named itself,
// and so on down, so isNamed is exact between two passes. Any other waiting vertex is not
// walked again: the next pass brings its history the holders it lacks. It reports whether
// any waiting vertex gained its first name, which may be all that vertex was waiting for.
// Runs under pendingMu.
func (d *DAG) nameParents(refs []vertexRef, holders producerSet) bool {
	gained := false

	for len(refs) > 0 {
		ref := refs[len(refs)-1]
		refs = refs[:len(refs)-1]

		name := d.nameOf(ref)
		if name == nil {
			continue
		}
		name.holders = name.holders.union(holders)

		entry := d.pendingVertices[ref.hash]
		if entry == nil || entry.round != ref.round || entry.recorded {
			continue
		}

		gained, entry.recorded = true, true
		refs = append(refs, entry.parents()...)
	}

	return gained
}

// nameOf returns the record of a named vertex, made at the first use, or nil when the vertex
// is stored. Runs under pendingMu.
func (d *DAG) nameOf(ref vertexRef) *pendingName {
	s := &d.pendingShares
	if name := s.names[ref]; name != nil {
		return name
	}
	if d.store.hasAt(ref) {
		return nil
	}

	if s.names == nil {
		s.names = make(map[vertexRef]*pendingName)
	}
	name := &pendingName{}
	s.names[ref] = name

	return name
}

// nameForCommit records what the stored history lacks under the commit loop's own
// share. It reports whether part of it already waits in the buffer: a vertex that only
// waited for a name is stored at the next retry of the buffer. This covers a stored
// vertex that lacks a parent, which an imported snapshot can leave.
func (d *DAG) nameForCommit(absent []vertexRef) bool {
	d.pendingMu.Lock()
	defer d.pendingMu.Unlock()

	// nameParents consumes its input, and the caller keeps its own.
	d.nameParents(slices.Clone(absent), producerSet{}.with(commitSlot))

	return slices.ContainsFunc(absent, func(ref vertexRef) bool {
		return d.pendingVertices[ref.hash] != nil
	})
}

// trimPendingNames forgets the names no share answers for any more, then bounds those
// that no waiting vertex backs, each share keeping its lowest rounds. Runs under
// pendingMu.
func (d *DAG) trimPendingNames() {
	names := d.pendingShares.names

	for ref, name := range names {
		if name.holders.empty() {
			delete(names, ref)
		}
	}

	if len(names) <= maxPendingShareNames {
		return
	}

	room := shareRoom{count: maxPendingShareNames}
	for _, ref := range d.unbackedNames() {
		names[ref].holders = room.admit(names[ref].holders, 0)
		if names[ref].holders.empty() {
			delete(names, ref)
		}
	}
}

// unbackedNames returns the names that no waiting vertex makes, lowest rounds first.
// Runs under pendingMu.
func (d *DAG) unbackedNames() []vertexRef {
	names := d.pendingShares.names
	for _, entry := range d.pendingVertices {
		if !entry.recorded {
			continue
		}
		for _, ref := range entry.parents() {
			if name := names[ref]; name != nil {
				name.backed = true
			}
		}
	}

	var unbacked []vertexRef
	for ref, name := range names {
		if !name.backed {
			unbacked = append(unbacked, ref)
		}
		name.backed = false
	}
	sortRefs(unbacked)

	return unbacked
}

// sortRefs orders references by round, then by hash so the order is total.
func sortRefs(refs []vertexRef) {
	slices.SortFunc(refs, func(a, b vertexRef) int {
		return cmp.Or(cmp.Compare(a.round, b.round), bytes.Compare(a.hash[:], b.hash[:]))
	})
}

// parentRefs returns the vertices a vertex of the given round names.
func parentRefs(vertex *types.Vertex, round uint64) []vertexRef {
	if round == 0 {
		return nil // round zero has nothing below it
	}

	hashes := appendParentHashes(nil, vertex)
	refs := make([]vertexRef, len(hashes))
	for i, hash := range hashes {
		refs[i] = vertexRef{hash: hash, round: round - 1}
	}

	return refs
}
