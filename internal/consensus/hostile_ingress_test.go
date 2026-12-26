package consensus

import (
	"testing"

	"BluePods/internal/types"
)

// storedLinks returns links to every vertex the node holds at the round, which is
// exactly what an honest producer cites in the next one.
func storedLinks(dag *DAG, round uint64) []parentLink {
	var links []parentLink
	for _, h := range dag.store.getByRound(round) {
		links = append(links, parentLink{hash: h, producer: extractProducer(dag.store.get(h))})
	}

	return links
}

// ingestRound delivers one round of vertices through AddVertex, each citing every
// vertex the node held at the previous round.
func ingestRound(t *testing.T, dag *DAG, vals []testValidator, round uint64) {
	t.Helper()

	var links []parentLink
	if round > 0 {
		links = storedLinks(dag, round-1)
	}

	for _, v := range vals {
		if !dag.AddVertex(buildTestVertexWithParentLinks(t, v, round, 0, links)) {
			t.Fatalf("round %d: honest vertex refused", round)
		}
	}
}

// TestIngress_ForgedCopyNeverDisplacesTheVertex delivers a forged copy of a vertex
// before the vertex itself, while its producer has yet to register. The copy carries
// the genuine identity, so a node that sets it aside unchecked refuses the genuine
// bytes as a duplicate and loses them when the producer becomes known.
func TestIngress_ForgedCopyNeverDisplacesTheVertex(t *testing.T) {
	cases := []struct {
		name  string
		forge func(t *testing.T, genuine []byte) []byte // forge builds the copy that arrives first
	}{
		{"corrupted signature", func(t *testing.T, genuine []byte) []byte {
			forged := append([]byte(nil), genuine...)
			types.GetRootAsVertex(forged, 0).SignatureBytes()[0] ^= 0xFF
			return forged
		}},
		{"corrupted body", func(t *testing.T, genuine []byte) []byte {
			forged := append([]byte(nil), genuine...)
			var link types.VertexLink
			if !types.GetRootAsVertex(forged, 0).Parents(&link, 0) {
				t.Fatal("the genuine vertex has no parent to corrupt")
			}
			link.HashBytes()[0] ^= 0xFF
			return forged
		}},
		{"identity of another vertex", func(t *testing.T, genuine []byte) []byte {
			forged := buildTestVertexWithParentLinks(t, newTestValidator(), 1, 0, nil)
			copy(types.GetRootAsVertex(forged, 0).HashBytes(), types.GetRootAsVertex(genuine, 0).HashBytes())
			return forged
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vals, vs := newTestValidatorSet(4)
			dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
			t.Cleanup(func() { dag.Close() })
			setEqualStake(dag, vals, 25)
			ingestRound(t, dag, vals, 0)

			joiner := newTestValidator()
			genuine := buildTestVertexWithParentLinks(t, joiner, 1, 0, storedLinks(dag, 0))

			dag.AddVertex(tc.forge(t, genuine))
			dag.AddVertex(genuine)

			dag.validators.Add(joiner.pubKey, "", [48]byte{})
			dag.processPendingVertices()

			if !dag.store.has(vertexHashOf(genuine)) {
				t.Fatalf("a forged copy sent first made the node lose the genuine vertex")
			}
		})
	}
}
