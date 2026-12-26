package sync

import (
	"context"
	"strings"
	"testing"

	"BluePods/internal/network"
)

// cannedPeer answers every request with the same bytes.
type cannedPeer struct {
	response []byte // response is what the peer answers
	request  []byte // request is the last request received
}

// Request records the request and returns the canned response.
func (p *cannedPeer) Request(_ context.Context, data []byte) ([]byte, error) {
	p.request = data
	return p.response, nil
}

// TestRequestSnapshot_CarriesItsOwnTag checks a snapshot travels under its own
// request and response tags and comes back decompressed.
func TestRequestSnapshot_CarriesItsOwnTag(t *testing.T) {
	want := []byte("snapshot bytes")

	compressed, err := CompressSnapshot(want)
	if err != nil {
		t.Fatalf("compress: %v", err)
	}

	response, err := HandleSnapshotRequest(&SnapshotManager{current: compressed})
	if err != nil {
		t.Fatalf("handle: %v", err)
	}

	peer := &cannedPeer{response: response}
	got, err := RequestSnapshot(peer)
	if err != nil {
		t.Fatalf("request: %v", err)
	}

	if string(got) != string(want) {
		t.Fatalf("snapshot = %q, want %q", got, want)
	}

	if !network.IsClientMessage(peer.request) || peer.request[0] != network.MsgTagGetSnapshot {
		t.Fatalf("request %x does not carry the snapshot tag", peer.request)
	}
}

// TestRequestSnapshot_RefusesOtherAnswers checks an answer that is not a snapshot is
// an error, whatever its bytes.
func TestRequestSnapshot_RefusesOtherAnswers(t *testing.T) {
	answers := map[string][]byte{
		"nothing":            nil,
		"tag alone":          {network.MsgTagGetSnapshotResp},
		"another tag":        {network.MsgTagHealthResp, 1, 2, 3},
		"not compressed":     append([]byte{network.MsgTagGetSnapshotResp}, "plain"...),
		"offset out of data": {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
	}

	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			if _, err := RequestSnapshot(&cannedPeer{response: answer}); err == nil {
				t.Fatal("answer accepted as a snapshot")
			}
		})
	}
}

// TestHandleSnapshotRequest_WithoutSnapshot checks a node that has built no snapshot
// says so instead of answering an empty one.
func TestHandleSnapshotRequest_WithoutSnapshot(t *testing.T) {
	_, err := HandleSnapshotRequest(&SnapshotManager{})
	if err == nil || !strings.Contains(err.Error(), "no snapshot available") {
		t.Fatalf("err = %v, want no snapshot available", err)
	}
}
