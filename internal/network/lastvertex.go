package network

import (
	"bytes"
	"encoding/binary"
	"fmt"
)

// The answer to this question may show that a node holds nothing from a producer, and
// that is a statement: one cut on its way must never pass for it. Both decoders therefore
// accept exactly what the encoders write, and nothing else.

const (
	// lastVertexReqSize is the size of a request: the tag and the producer's key.
	lastVertexReqSize = 1 + 32

	// lastVertexRespHeader is the size of an answer without its vertex: the tag, the held
	// flag, the lowest round and the length of the vertex.
	lastVertexRespHeader = 1 + 1 + 8 + 4
)

// GetLastVertexRequest asks a node for the last vertex it holds from one producer.
type GetLastVertexRequest struct {
	Producer [32]byte // Producer is the key of the producer asked about
}

// EncodeGetLastVertex encodes a last-vertex request.
// Format: [1B tag] [32B producer].
func EncodeGetLastVertex(req *GetLastVertexRequest) []byte {
	return append([]byte{MsgTagGetLastVertex}, req.Producer[:]...)
}

// DecodeGetLastVertex decodes a last-vertex request, and refuses any other length.
func DecodeGetLastVertex(data []byte) (*GetLastVertexRequest, error) {
	if len(data) != lastVertexReqSize || data[0] != MsgTagGetLastVertex {
		return nil, fmt.Errorf("not a get-last-vertex message")
	}

	return &GetLastVertexRequest{Producer: [32]byte(data[1:])}, nil
}

// GetLastVertexResponse says what a node holds from a producer, and from which round on
// that can be believed.
type GetLastVertexResponse struct {
	Held        bool   // Held reports whether the node holds any vertex, whoever produced it
	LowestRound uint64 // LowestRound is the lowest round the node holds a vertex at, when Held
	Vertex      []byte // Vertex is the last serialized vertex of the producer, empty when the node holds none
}

// EncodeGetLastVertexResp encodes a last-vertex response. A node that holds nothing has no
// round and no vertex to show, so neither is written.
// Format: [1B tag] [1B held] [8B lowest round] [4B vertex length] [vertex bytes].
func EncodeGetLastVertexResp(resp *GetLastVertexResponse) []byte {
	buf := make([]byte, lastVertexRespHeader, lastVertexRespHeader+len(resp.Vertex))
	buf[0] = MsgTagGetLastVertexResp

	if !resp.Held {
		return buf
	}

	buf[1] = 1
	binary.BigEndian.PutUint64(buf[2:10], resp.LowestRound)
	binary.BigEndian.PutUint32(buf[10:lastVertexRespHeader], uint32(len(resp.Vertex)))

	return append(buf, resp.Vertex...)
}

// DecodeGetLastVertexResp decodes a last-vertex response. It refuses one that is not
// byte for byte what a node writes: cut, longer than it says, or contradicting itself.
func DecodeGetLastVertexResp(data []byte) (*GetLastVertexResponse, error) {
	if len(data) < lastVertexRespHeader || data[0] != MsgTagGetLastVertexResp {
		return nil, fmt.Errorf("not a get-last-vertex response")
	}

	resp := &GetLastVertexResponse{
		Held:        data[1] == 1,
		LowestRound: binary.BigEndian.Uint64(data[2:10]),
		Vertex:      data[lastVertexRespHeader:],
	}

	if !bytes.Equal(EncodeGetLastVertexResp(resp), data) {
		return nil, fmt.Errorf("truncated or malformed get-last-vertex response")
	}

	return resp, nil
}
