package client

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// TestParseRequested checks what a node answers is parsed only when it is the object
// asked for.
func TestParseRequested(t *testing.T) {
	wanted := [32]byte{1}

	b := flatbuffers.NewBuilder(128)
	id, owner, content := b.CreateByteVector(wanted[:]), b.CreateByteVector(make([]byte, 32)), b.CreateByteVector([]byte("content"))
	types.ObjectStart(b)
	types.ObjectAddId(b, id)
	types.ObjectAddOwner(b, owner)
	types.ObjectAddVersion(b, 3)
	types.ObjectAddContent(b, content)
	b.Finish(types.ObjectEnd(b))
	whole := b.FinishedBytes()

	info, err := parseRequested(whole, wanted)
	if err != nil {
		t.Fatalf("object refused: %v", err)
	}
	if info.ID != wanted || info.Version != 3 || string(info.Content) != "content" {
		t.Fatalf("object misread: %+v", info)
	}

	if _, err := parseRequested(whole, [32]byte{2}); err == nil {
		t.Error("another object accepted")
	}

	for name, data := range map[string][]byte{
		"nothing":    nil,
		"malformed":  {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"cut object": whole[:len(whole)/2],
	} {
		if _, err := parseRequested(data, wanted); err == nil {
			t.Errorf("%s accepted as an object", name)
		}
	}
}
