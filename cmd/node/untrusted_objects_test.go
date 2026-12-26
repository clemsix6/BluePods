package main

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// malformed is a message no one would build: a table offset far outside its bytes.
var malformed = []byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0}

// objectNamed builds an object carrying the given ID.
func objectNamed(id [32]byte) []byte {
	b := flatbuffers.NewBuilder(128)
	idVec := b.CreateByteVector(id[:])

	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// TestIsObject checks which answers of a holder this node hands on as the object it
// asked for.
func TestIsObject(t *testing.T) {
	wanted := [32]byte{1}
	whole := objectNamed(wanted)

	cases := map[string]struct {
		data []byte // data is what the holder answered
		want bool   // want is whether it is the object asked for
	}{
		"the object":     {whole, true},
		"no answer":      {nil, false},
		"malformed":      {malformed, false},
		"cut object":     {whole[:len(whole)-8], false},
		"another object": {objectNamed([32]byte{2}), false},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			if got := isObject(tc.data, wanted); got != tc.want {
				t.Fatalf("isObject = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestGossip_MalformedMessagesAreDropped checks that what a peer pushes, whether it
// names a transaction or a vertex, is dropped when malformed.
func TestGossip_MalformedMessagesAreDropped(t *testing.T) {
	n := submitTestNode(t)

	for name, data := range map[string][]byte{
		"nothing":            nil,
		"vertex":             malformed,
		"transaction":        network.EncodeGossipTx(malformed),
		"nothing as a tx":    network.EncodeGossipTx(nil),
		"zeros":              make([]byte, 64),
		"zeros as a tx":      network.EncodeGossipTx(make([]byte, 64)),
		"object as a vertex": objectNamed([32]byte{1}),
	} {
		t.Run(name, func(t *testing.T) {
			logs := captureEvents(t)
			n.handleGossipMessage(&network.Peer{}, data)

			refused := len(eventsNamed(t, logs, "consensus.vertex.rejected")) + len(eventsNamed(t, logs, "ingress.tx.rejected"))
			if refused != 1 {
				t.Fatalf("%d rejections recorded, want 1", refused)
			}
		})
	}
}
