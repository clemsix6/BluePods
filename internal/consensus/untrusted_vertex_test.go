package consensus

import (
	"encoding/binary"
	"encoding/hex"
	"sort"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/events"
	"BluePods/internal/types"
	"BluePods/internal/validation"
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

// sparseATX builds a transaction of the given argument size whose references and
// objects leave out every field they can. A node that rebuilds it writes them out, so it
// is the transaction that grows the most on its way into a vertex.
func sparseATX(args int) []byte {
	const entries = 200

	b := flatbuffers.NewBuilder(2 << 20)

	table := func(start func(*flatbuffers.Builder), end func(*flatbuffers.Builder) flatbuffers.UOffsetT) []flatbuffers.UOffsetT {
		tables := make([]flatbuffers.UOffsetT, entries)
		for i := range tables {
			start(b)
			tables[i] = end(b)
		}

		return tables
	}

	refs := endOffsetVector(b, table(types.ObjectRefStart, types.ObjectRefEnd), types.TransactionStartReadRefsVector)
	argsVec := b.CreateByteVector(make([]byte, args))
	types.TransactionStart(b)
	types.TransactionAddReadRefs(b, refs)
	types.TransactionAddArgs(b, argsVec)
	tx := types.TransactionEnd(b)

	objects := endOffsetVector(b, table(types.ObjectStart, types.ObjectEnd), types.AttestedTransactionStartObjectsVector)
	proofs := endOffsetVector(b, table(types.QuorumProofStart, types.QuorumProofEnd), types.AttestedTransactionStartProofsVector)

	types.AttestedTransactionStart(b)
	types.AttestedTransactionAddTransaction(b, tx)
	types.AttestedTransactionAddObjects(b, objects)
	types.AttestedTransactionAddProofs(b, proofs)
	b.Finish(types.AttestedTransactionEnd(b))

	return b.FinishedBytes()
}

// TestTransactionLimit_SameAtEveryDoor checks a transaction gets the same answer where
// it is submitted and where a vertex carrying it is received: the largest one a node
// takes goes through, whatever its producer writes out on the way, and one byte more is
// refused in both places.
func TestTransactionLimit_SameAtEveryDoor(t *testing.T) {
	accepted := func(args int) bool { return validation.VerifyAttestedTx(sparseATX(args)) == nil }
	largest := sort.Search(1<<20, func(args int) bool { return !accepted(args) }) - 1
	if largest <= 0 || !accepted(largest) {
		t.Fatalf("no largest transaction found (%d)", largest)
	}

	for name, tc := range map[string]struct {
		args  int  // args is the size of the transaction's arguments
		taken bool // taken is whether every node must take it
	}{
		"at the limit":         {largest, true},
		"one byte above":       {largest + 1, false},
		"far above, but valid": {2 << 20, false},
	} {
		t.Run(name, func(t *testing.T) {
			validators, vs := newTestValidatorSet(4)
			producer := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithListenerMode())
			defer producer.Close()
			receiver := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[1].privKey, nil, WithListenerMode())
			defer receiver.Close()

			tx, waiting := sparseATX(tc.args), newWaitingDAG(t)
			if waiting.SubmitTx(tx); (len(waiting.takePendingTxs()) == 1) != tc.taken {
				t.Fatalf("submitted: taken = %v, want %v", !tc.taken, tc.taken)
			}

			// A producer that checks nothing puts it in its vertex anyway.
			if got := receiver.AddVertex(producer.buildVertex(0, nil, [][]byte{tx})); got != tc.taken {
				t.Fatalf("received in a vertex: taken = %v, want %v", got, tc.taken)
			}
		})
	}
}
