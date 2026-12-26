package client

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
	"BluePods/test/fuzzguard"
)

// fuzzObject builds a well-formed object.
func fuzzObject() []byte {
	b := flatbuffers.NewBuilder(256)
	id, owner, content := b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, 32)), b.CreateByteVector([]byte("content"))

	types.ObjectStart(b)
	types.ObjectAddId(b, id)
	types.ObjectAddOwner(b, owner)
	types.ObjectAddContent(b, content)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// FuzzNodeAnswers checks what a client parses out of the answers of a node it does
// not trust.
func FuzzNodeAnswers(f *testing.F) {
	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})
	f.Add(fuzzObject())
	f.Add(make([]byte, network.IndexAnchorHeaderSize))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			_, _ = parseAnchorRecord(data)
			_, _ = decodeValidatorLeaves([][]byte{data})
			ParseObject(data)
		})
	})
}
