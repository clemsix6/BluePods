package client

import (
	"fmt"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// fakeNode answers a client from memory and keeps what it is given to submit.
type fakeNode struct {
	objects    map[[32]byte][]byte // objects are the objects it serves
	validators []ValidatorInfo     // validators are the ones it reports
	submitted  [][]byte            // submitted are the bodies received, in order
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
		return n.answerValidators(), nil
	case network.MsgTagGetObject:
		return n.answerObject(request)
	case network.MsgTagSubmitTx:
		return n.answerSubmit(request)
	}

	return nil, fmt.Errorf("unexpected request %#x", tag)
}

// answerValidators reports the validators.
func (n *fakeNode) answerValidators() []byte {
	resp := &network.GetValidatorsResponse{}
	for _, v := range n.validators {
		resp.Validators = append(resp.Validators, network.ValidatorEntry{Pubkey: v.Pubkey, QUICAddr: v.QUICAddr})
	}

	return network.EncodeGetValidatorsResp(resp)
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

	n.submitted = append(n.submitted, body.Body)

	return network.EncodeSubmitTxResp(&network.SubmitTxResponse{Hash: make([]byte, 32)}), nil
}

// clientOf returns a client of the fake node.
func clientOf(n *fakeNode) *Client {
	return NewClientOver(NewTransport(n.answer), testPod())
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
