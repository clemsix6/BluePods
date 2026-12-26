package consensus

import (
	"encoding/binary"
	"encoding/hex"
	"testing"

	"BluePods/internal/events"
	"BluePods/internal/types"
)

// parentsSlot is the vtable slot of a vertex's parents.
const parentsSlot = 12

// TestAddVertex_RefusesMalformedVertices checks bytes that are not a whole vertex are
// refused before anything keeps them. The producer is unknown on purpose: that is what
// sends a vertex to the pending buffer, which reads its parents again later, on the
// commit path, where nothing could recover.
func TestAddVertex_RefusesMalformedVertices(t *testing.T) {
	validators, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()

	build := func(alter func(vertex []byte, field, vector uint32)) []byte {
		vertex := buildTestVertex(t, newTestValidator(), 1, []Hash{{1}, {2}}, 0)
		table := types.GetRootAsVertex(vertex, 0).Table()
		field := uint32(table.Pos) + uint32(table.Offset(parentsSlot))
		alter(vertex, field, field+binary.LittleEndian.Uint32(vertex[field:]))

		return vertex
	}

	cases := map[string][]byte{
		"nothing":                     nil,
		"offset outside the message":  {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"parents outside the message": build(func(v []byte, field, _ uint32) { binary.LittleEndian.PutUint32(v[field:], 1<<30) }),
		"billions of parents":         build(func(v []byte, _, vector uint32) { binary.LittleEndian.PutUint32(v[vector:], 1<<31-1) }),
		"a parent outside":            build(func(v []byte, _, vector uint32) { binary.LittleEndian.PutUint32(v[vector+4:], 1<<30) }),
	}

	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			logs := captureEvents(t)

			if dag.AddVertex(data) {
				t.Fatal("malformed vertex accepted")
			}

			if len(dag.pendingVertices) != 0 {
				t.Fatal("malformed vertex kept for later")
			}

			rejected := eventsNamed(t, logs, events.EvVertexRejected)
			if len(rejected) != 1 || rejected[0]["reason"] != "malformed" {
				t.Fatalf("want one rejection as malformed, got %v", rejected)
			}

			if want := hex.EncodeToString(make([]byte, 32)); rejected[0]["vertex"] != want {
				t.Fatalf("rejected vertex = %v, want the zero hash", rejected[0]["vertex"])
			}
		})
	}

	if dag.AddVertex(buildTestVertex(t, newTestValidator(), 1, []Hash{{1}, {2}}, 0)); len(dag.pendingVertices) != 1 {
		t.Fatal("a whole vertex by an unknown producer must still wait for its producer")
	}
}
