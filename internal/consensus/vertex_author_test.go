package consensus

import (
	"bytes"
	"testing"
)

// TestVertexAuthor reads who signed a vertex. Only a signature that verifies over the
// vertex's own content names anyone, whatever its round, its epoch and what the chain
// would think of it.
func TestVertexAuthor(t *testing.T) {
	author, other := newTestValidator(), newTestValidator()

	for _, round := range []uint64{0, 7, 1 << 40} {
		data := buildTestVertex(t, author, round, nil, round/2)
		if got, at, ok := VertexAuthor(data); !ok || got != author.pubKey || at != round {
			t.Errorf("round %d: author %x, round %d, %v", round, got[:4], at, ok)
		}
	}

	// The same bytes under the name of another key: the hash no longer covers them.
	stolen := bytes.ReplaceAll(buildTestVertex(t, author, 3, nil, 0), author.pubKey[:], other.pubKey[:])

	// A header that is right for the other key, and a signature the other never made.
	forger := other
	forger.privKey = author.privKey
	forged := buildTestVertex(t, forger, 3, nil, 0)

	whole := buildTestVertex(t, author, 3, nil, 0)
	refused := map[string][]byte{
		"another producer written in": stolen,
		"signed by another key":       forged,
		"nothing":                     nil,
		"offset out of the data":      {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"zeros":                       make([]byte, 64),
		"cut in the middle":           whole[:len(whole)/2],
	}
	for name, data := range refused {
		if got, _, ok := VertexAuthor(data); ok {
			t.Errorf("%s: read as signed by %x", name, got[:4])
		}
	}
}
