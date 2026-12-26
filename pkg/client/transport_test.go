package client

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"BluePods/internal/network"
)

// TestTransport_AsksThroughItsSender checks a question goes out as the node reads it, and
// its answer comes back decoded.
func TestTransport_AsksThroughItsSender(t *testing.T) {
	want := &network.StatusResponse{Round: 42, Epoch: 3}
	var asked [][]byte

	transport := NewTransport(func(request []byte) ([]byte, error) {
		asked = append(asked, request)

		return network.EncodeStatusResp(want), nil
	})

	got, err := transport.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}

	if got.Round != want.Round || got.Epoch != want.Epoch {
		t.Errorf("status = %+v, want %+v", got, want)
	}

	if len(asked) != 1 || !bytes.Equal(asked[0], network.EncodeStatus()) {
		t.Errorf("requests = %x, want one status request", asked)
	}
}

// TestTransport_ErrorNamesTheQuestion checks a failure says what was asked and keeps its
// cause.
func TestTransport_ErrorNamesTheQuestion(t *testing.T) {
	cause := errors.New("no way to the node")
	transport := NewTransport(func([]byte) ([]byte, error) { return nil, cause })

	_, err := transport.Status()
	if !errors.Is(err, cause) {
		t.Errorf("error = %v, want the cause wrapped", err)
	}

	if err == nil || !strings.Contains(err.Error(), "status") {
		t.Errorf("error = %v, want it to name the question", err)
	}
}
