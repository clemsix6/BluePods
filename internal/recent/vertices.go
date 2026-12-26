package recent

import (
	"cmp"
	"slices"
	"unsafe"

	"BluePods/internal/consensus"
)

// vertexSize is the memory of one vertex.
const vertexSize = int(unsafe.Sizeof(Vertex{}))

// Vertex is what a node remembers of a vertex. Quiet rounds hold little else, so its size
// sets how far back the window reaches: its round, and what it says of weights, are kept
// once by the round that holds it.
type Vertex struct {
	Hash     consensus.Hash  // Hash identifies the vertex
	Producer *consensus.Hash // Producer is the key of the validator that signed it, one copy for the whole window; it must not be written
	At       int64           // At is when this node stored it, in Unix milliseconds of its own clock, 0 when unknown
	Txs      uint32          // Txs is the number of transactions it carries, copies included
	weighed  bool            // weighed is true once the weight of its producer was told with it
	twin     bool            // twin is true when its producer had signed another vertex of the round
}

// addVertex records a vertex, or completes the one already recorded. Of what completes it,
// only what it changes of the round is announced.
func (w *Window) addVertex(told consensus.StoredVertex) {
	entry := w.ensure(told.Round)
	known, signed, weighed := entry.find(told)
	before, total := entry.Signed, entry.Total
	entry.weigh(told, weighed)

	if known >= 0 {
		w.completeVertex(entry, known, told)
		if entry.Signed != before || entry.Total != total {
			w.draft.addRound(entry.Number)
		}
		return
	}

	held := cap(entry.Vertices)
	w.makeRoom(entry)
	entry.Vertices = append(entry.Vertices, Vertex{
		Hash:     told.Hash,
		Producer: w.sign(told.Producer, told.Round, signed),
		At:       told.At,
		Txs:      told.Txs,
		weighed:  told.Weight > 0,
		twin:     signed,
	})
	w.charge(entry, (cap(entry.Vertices)-held)*vertexSize)

	w.draft.addVertex(entry, VertexEntry{Producer: w.producerNumber(told.Producer), Txs: told.Txs, At: told.At})
}

// makeRoom gives a full round the room the round before it needed: they have nearly the same
// producers, and doubling would leave spare room in every round.
func (w *Window) makeRoom(entry *roundEntry) {
	if len(entry.Vertices) < cap(entry.Vertices) {
		return
	}

	before := w.at(entry.Number - 1)
	if before == nil || len(before.Vertices) <= len(entry.Vertices) {
		return
	}

	entry.Vertices = append(slices.Grow([]Vertex(nil), len(before.Vertices)), entry.Vertices...)
}

// completeVertex fills what was not known of a recorded vertex, and keeps what was. A
// correction replaces the slice, since readers may hold it.
func (w *Window) completeVertex(entry *roundEntry, known int, told consensus.StoredVertex) {
	v := entry.Vertices[known]
	v.At = cmp.Or(v.At, told.At)
	v.weighed = v.weighed || told.Weight > 0

	if v == entry.Vertices[known] {
		return
	}

	held := cap(entry.Vertices)
	entry.Vertices = slices.Clone(entry.Vertices)
	entry.Vertices[known] = v
	w.charge(entry, (cap(entry.Vertices)-held)*vertexSize)
}

// find returns the place of a vertex, -1 when it is new, whether its producer already
// signed the round, and whether the weight of that producer is already counted.
func (e *roundEntry) find(told consensus.StoredVertex) (known int, signed, weighed bool) {
	known = -1

	for i := range e.Vertices {
		held := &e.Vertices[i]
		if held.Hash == told.Hash {
			known = i
		}

		if *held.Producer == told.Producer {
			signed = true
			weighed = weighed || held.weighed
		}
	}

	return known, signed, weighed
}

// weigh adds to the round what a vertex says of its weight. The holders may grow between two
// vertices: the last total told wins, and bounds what signed.
func (e *roundEntry) weigh(told consensus.StoredVertex, weighed bool) {
	if !weighed {
		e.weight += told.Weight
	}

	if told.Total != 0 {
		e.Total = told.Total
	}

	e.Signed = e.weight
	if e.Total != 0 {
		e.Signed = min(e.weight, e.Total)
	}
}
