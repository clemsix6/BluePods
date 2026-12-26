package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"math"
	"testing"
	"time"

	"BluePods/internal/network"
	"BluePods/pkg/client"
)

// requestTestTimeout is far above a local round-trip.
const requestTestTimeout = 5 * time.Second

// TestUntrustedRequests_LeaveTheNodeServing sends a serving node, over real QUIC,
// requests that name no type, lie about themselves or ask for everything. Each one
// must come back at once, and the node must still answer an ordinary request.
func TestUntrustedRequests_LeaveTheNodeServing(t *testing.T) {
	_, producer, _ := ed25519.GenerateKey(rand.Reader)
	vertex, _ := buildRound0Vertex(t, producer)
	server := startServingNode(t, producer, vertex)

	sender := newFetchTestNode(t)
	if err := sender.network.Start(); err != nil {
		t.Fatalf("start sender: %v", err)
	}

	peer, err := sender.network.Connect(server.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	requests := map[string][]byte{
		"empty":                  {},
		"offset out of the data": {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"zeros":                  make([]byte, 64),
		"snapshot, none built":   {network.MsgTagGetSnapshot},
		"every round":            network.EncodeGetVertexRange(&network.GetVertexRangeRequest{To: math.MaxUint64}),
		"rounds nobody has":      network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: 1 << 63, To: math.MaxUint64}),
	}

	for name, request := range requests {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), requestTestTimeout)
			defer cancel()

			if _, err := peer.Request(ctx, request); ctx.Err() != nil {
				t.Fatalf("request still running: %v", err)
			}

			if ok, err := client.NewQUICTransport(server.network.Addr()).Health(); err != nil || !ok {
				t.Fatalf("node no longer answers: %v", err)
			}
		})
	}
}
