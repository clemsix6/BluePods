package consensus

import "BluePods/internal/types"

// VertexAuthor returns the key that signed a serialized vertex and the round it was
// signed for. ok is false when data is no readable vertex, or when its signature does not
// verify over the hash recomputed from its own content: the producer such a vertex names
// is only a claim, which anyone can write.
//
// It says who signed, and nothing about whether the vertex is valid for the chain. The
// input is untrusted: a crafted buffer can panic on any field access, and is then no
// vertex at all.
func VertexAuthor(data []byte) (author Hash, round uint64, ok bool) {
	defer func() {
		if recover() != nil {
			author, round, ok = Hash{}, 0, false
		}
	}()

	if len(data) < minVertexSize {
		return Hash{}, 0, false
	}

	// The check a vertex passes to enter the store. It reads nothing of the engine, which
	// a node asking this question does not have yet.
	var engine *DAG
	v := types.GetRootAsVertex(data, 0)
	if err := engine.validateSignature(v); err != nil {
		return Hash{}, 0, false
	}

	return extractProducer(v), v.Round(), true
}
