package client

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// clientObject builds the object with the given ID.
func clientObject(id [32]byte) []byte {
	b := flatbuffers.NewBuilder(128)
	idVec, owner, content := b.CreateByteVector(id[:]), b.CreateByteVector(make([]byte, 32)), b.CreateByteVector([]byte("content"))

	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddOwner(b, owner)
	types.ObjectAddVersion(b, 3)
	types.ObjectAddContent(b, content)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// TestGetObject_RefusesAnotherObject asks a node that answers every read with the same
// object, whichever is asked for.
func TestGetObject_RefusesAnotherObject(t *testing.T) {
	served := [32]byte{1}

	_, key, _ := ed25519.GenerateKey(rand.Reader)
	node, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("network: %v", err)
	}
	t.Cleanup(func() { node.Close() })

	node.OnRequest(func(*network.Peer, []byte) ([]byte, error) {
		return network.EncodeGetObjectResp(&network.GetObjectResponse{Found: true, Data: clientObject(served)}), nil
	})
	if err := node.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	c := &Client{transport: NewQUICTransport(node.Addr())}

	for name, read := range map[string]func([32]byte) (*ObjectInfo, error){
		"get object":       c.GetObject,
		"get object local": c.GetObjectLocal,
	} {
		t.Run(name, func(t *testing.T) {
			if info, err := read(served); err != nil || info.ID != served {
				t.Fatalf("the object asked for was refused: %v", err)
			}
			if _, err := read([32]byte{2}); err == nil {
				t.Fatal("another object passed for the one asked for")
			}
		})
	}
}

// TestParseRequested checks what a node answers is parsed only when it is the object
// asked for.
func TestParseRequested(t *testing.T) {
	wanted := [32]byte{1}
	whole := clientObject(wanted)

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
