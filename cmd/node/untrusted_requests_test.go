package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"io"
	"math"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/network"
	"BluePods/pkg/client"
)

// requestTestTimeout is far above a local round-trip.
const requestTestTimeout = 5 * time.Second

// TestUntrustedRequests_LeaveTheNodeServing sends a serving node, over real QUIC,
// requests that name no type, lie about themselves or ask for everything, from a client
// nobody knows and from a node of the mesh. Each one must come back at once, and the
// node must still answer an ordinary request.
func TestUntrustedRequests_LeaveTheNodeServing(t *testing.T) {
	_, producer, _ := ed25519.GenerateKey(rand.Reader)
	vertex, _ := buildRound0Vertex(t, producer)
	server := startServingNode(t, producer, vertex)

	mesh := newFetchTestNode(t)
	if err := mesh.network.Start(); err != nil {
		t.Fatalf("start sender: %v", err)
	}

	peer, err := mesh.network.Connect(server.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	senders := map[string]func(ctx context.Context, request []byte){
		"anonymous client": func(ctx context.Context, request []byte) { sendAnonymously(ctx, t, server.network.Addr(), request) },
		"mesh peer":        func(ctx context.Context, request []byte) { peer.Request(ctx, request) },
	}

	requests := map[string][]byte{
		"empty":                  {},
		"offset out of the data": {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"zeros":                  make([]byte, 64),
		"snapshot, none built":   {network.MsgTagGetSnapshot},
		"every round":            network.EncodeGetVertexRange(&network.GetVertexRangeRequest{To: math.MaxUint64}),
		"rounds nobody has":      network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: 1 << 63, To: math.MaxUint64}),
	}

	for from, send := range senders {
		for name, request := range requests {
			t.Run(from+"/"+name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), requestTestTimeout)
				defer cancel()

				if send(ctx, request); ctx.Err() != nil {
					t.Fatal("request still running")
				}

				if ok, err := client.NewQUICTransport(server.network.Addr()).Health(); err != nil || !ok {
					t.Fatalf("node no longer answers: %v", err)
				}
			})
		}
	}
}

// sendAnonymously sends raw request bytes over a connection without a certificate, as
// anyone who knows the node's address can, and waits for the node to end the exchange.
func sendAnonymously(ctx context.Context, t *testing.T, addr string, request []byte) {
	t.Helper()

	conn := dialClient(ctx, t, addr)

	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}

	deadline, _ := ctx.Deadline()
	stream.SetDeadline(deadline)

	if _, err := stream.Write(binary.BigEndian.AppendUint32(nil, uint32(len(request)))); err != nil {
		t.Fatalf("write length: %v", err)
	}
	if _, err := stream.Write(request); err != nil {
		t.Fatalf("write request: %v", err)
	}

	io.ReadAll(stream)
}

// dialClient opens a connection without a certificate, closed when the test ends.
func dialClient(ctx context.Context, t *testing.T, addr string) *quic.Conn {
	t.Helper()

	conn, err := network.Dial(ctx, addr, &tls.Config{InsecureSkipVerify: true, NextProtos: []string{registrationALPN}}, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })

	return conn
}

// TestClientsPerIP_IsTheOperatorsChoice checks how many clients of one address a node serves
// is what its configuration says.
func TestClientsPerIP_IsTheOperatorsChoice(t *testing.T) {
	for _, allowed := range []int{1, 20} {
		_, key, _ := ed25519.GenerateKey(rand.Reader)
		n := &Node{cfg: &Config{PrivateKey: key, QUICAddress: "127.0.0.1:0", ClientsPerIP: allowed}}
		if err := n.initNetwork(); err != nil {
			t.Fatalf("create the network: %v", err)
		}
		if err := n.network.Start(); err != nil {
			t.Fatalf("start the network: %v", err)
		}
		t.Cleanup(func() { n.network.Close() })

		var clients []*quic.Conn
		for range allowed + 1 {
			clients = append(clients, dialClient(t.Context(), t, n.network.Addr()))
		}

		refused := func() (count int) {
			for _, conn := range clients {
				if conn.Context().Err() != nil {
					count++
				}
			}

			return count
		}
		awaitRefusal := time.Now().Add(10 * time.Second)
		for refused() == 0 && time.Now().Before(awaitRefusal) {
			time.Sleep(10 * time.Millisecond)
		}

		if got := refused(); got != 1 {
			t.Errorf("%d clients allowed per IP: %d refused of %d, want 1", allowed, got, len(clients))
		}
	}
}
