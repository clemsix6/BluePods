package network

import (
	"bytes"
	"testing"
)

// TestGetLastVertexRoundTrip checks that the request routes as one, carries its producer,
// and is refused in any other length or under another tag.
func TestGetLastVertexRoundTrip(t *testing.T) {
	request := EncodeGetLastVertex(&GetLastVertexRequest{Producer: [32]byte{0xAA, 31: 0xBB}})
	if !IsClientMessage(request) {
		t.Fatal("the request is not routed to a handler")
	}

	got, err := DecodeGetLastVertex(request)
	if err != nil || got.Producer != [32]byte{0xAA, 31: 0xBB} {
		t.Fatalf("read back %v, %v", got, err)
	}

	for size := range request {
		if _, err := DecodeGetLastVertex(request[:size]); err == nil {
			t.Errorf("accepted the first %d bytes of %d", size, len(request))
		}
	}
	for name, data := range map[string][]byte{
		"bytes left over": append(bytes.Clone(request), 0),
		"another message": append([]byte{MsgTagGetVertex}, request[1:]...),
	} {
		if _, err := DecodeGetLastVertex(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestGetLastVertexRespRoundTrip checks that each state a node can be in is read back as
// it was written, and that no part of the answer passes for the whole.
func TestGetLastVertexRespRoundTrip(t *testing.T) {
	for name, want := range map[string]GetLastVertexResponse{
		"holds nothing":             {},
		"none from this producer":   {Held: true, LowestRound: 7},
		"one from it, from round 0": {Held: true, Vertex: []byte("vertex")},
		"one from it, later":        {Held: true, LowestRound: 1 << 40, Vertex: []byte("vertex")},
	} {
		t.Run(name, func(t *testing.T) {
			data := EncodeGetLastVertexResp(&want)
			if IsClientMessage(data) {
				t.Error("the answer is routed as a request")
			}

			got, err := DecodeGetLastVertexResp(data)
			if err != nil {
				t.Fatalf("read back: %v", err)
			}
			if got.Held != want.Held || got.LowestRound != want.LowestRound || !bytes.Equal(got.Vertex, want.Vertex) {
				t.Errorf("read back %+v, want %+v", got, want)
			}

			for size := range data {
				if _, err := DecodeGetLastVertexResp(data[:size]); err == nil {
					t.Errorf("accepted the first %d bytes of %d", size, len(data))
				}
			}
		})
	}
}

// TestDecodeGetLastVertexResp_Refusals reads answers no node writes.
func TestDecodeGetLastVertexResp_Refusals(t *testing.T) {
	whole := EncodeGetLastVertexResp(&GetLastVertexResponse{Held: true, LowestRound: 7, Vertex: []byte("vertex")})
	edited := func(at int, value byte) []byte {
		data := bytes.Clone(whole)
		data[at] = value

		return data
	}

	for name, data := range map[string][]byte{
		"bytes left over":               append(bytes.Clone(whole), 0),
		"another message":               edited(0, MsgTagGetVertexRangeResp),
		"neither held nor empty":        edited(1, 2),
		"holds nothing, yet has rounds": edited(1, 0),
		"a longer vertex announced":     edited(lastVertexRespHeader-1, 7),
		"a shorter vertex announced":    edited(lastVertexRespHeader-1, 5),
		"a vertex of any size at all":   edited(lastVertexRespHeader-4, 0xFF),
	} {
		if _, err := DecodeGetLastVertexResp(data); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
