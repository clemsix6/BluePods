package client

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"sync"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// fakeNode answers a client from memory and keeps what it is given to submit.
type fakeNode struct {
	mu        sync.Mutex          // mu protects submitted
	objects   map[[32]byte][]byte // objects are the objects it serves
	submitted [][]byte            // submitted are the bodies received, in order
}

// answer is the node's side of one exchange.
func (n *fakeNode) answer(request []byte) ([]byte, error) {
	tag, err := network.MessageTag(request)
	if err != nil {
		return nil, err
	}

	switch tag {
	case network.MsgTagStatus:
		return network.EncodeStatusResp(&network.StatusResponse{}), nil
	case network.MsgTagGetValidators:
		return network.EncodeGetValidatorsResp(&network.GetValidatorsResponse{}), nil
	case network.MsgTagGetObject:
		return n.answerObject(request)
	case network.MsgTagSubmitTx:
		return n.answerSubmit(request)
	}

	return nil, fmt.Errorf("unexpected request %#x", tag)
}

// answerObject serves an object, or says it is not there.
func (n *fakeNode) answerObject(request []byte) ([]byte, error) {
	asked, err := network.DecodeGetObject(request)
	if err != nil {
		return nil, err
	}

	data, found := n.objects[asked.ObjectID]

	return network.EncodeGetObjectResp(&network.GetObjectResponse{Found: found, Data: data}), nil
}

// answerSubmit accepts any body and keeps it.
func (n *fakeNode) answerSubmit(request []byte) ([]byte, error) {
	body, err := network.DecodeSubmitTx(request)
	if err != nil {
		return nil, err
	}

	n.mu.Lock()
	defer n.mu.Unlock()
	n.submitted = append(n.submitted, body.Body)

	return network.EncodeSubmitTxResp(&network.SubmitTxResponse{Hash: make([]byte, 32)}), nil
}

// received returns the bodies submitted so far.
func (n *fakeNode) received() [][]byte {
	n.mu.Lock()
	defer n.mu.Unlock()

	return n.submitted
}

// clientOf returns a client of the fake node.
func clientOf(t *testing.T, n *fakeNode) *Client {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	server, err := network.NewNode(network.Config{PrivateKey: priv, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	t.Cleanup(func() { server.Close() })

	server.OnRequest(func(_ *network.Peer, request []byte) ([]byte, error) { return n.answer(request) })
	if err := server.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}

	c, err := NewClient(server.Addr(), testPod())
	if err != nil {
		t.Fatalf("create client: %v", err)
	}

	return c
}

// objectBytes encodes an object as a node serves it.
func objectBytes(id [32]byte, version uint64, replication uint16) []byte {
	builder := flatbuffers.NewBuilder(256)
	idVec := builder.CreateByteVector(id[:])

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, version)
	types.ObjectAddReplication(builder, replication)
	builder.Finish(types.ObjectEnd(builder))

	return builder.FinishedBytes()
}
