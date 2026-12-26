package main

import (
	"context"
	"crypto/ed25519"
	"testing"
	"time"

	"BluePods/internal/aggregation"
	"BluePods/internal/network"
	"BluePods/internal/sync"
	"BluePods/test/fuzzguard"
)

// newFuzzNode builds a node with everything its message handlers read, listening on
// a local port and connected to nobody.
func newFuzzNode(tb testing.TB) *Node {
	tb.Helper()

	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	n, db := bootstrapTestNode(tb, tb.TempDir(), key)

	server, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		tb.Fatalf("network: %v", err)
	}

	tb.Cleanup(func() {
		n.dag.Close()
		server.Close()
		db.Close()
	})

	n.network, n.stats, n.txIndex = server, newStats(), newTxStatusIndex()
	n.attHandler = aggregation.NewHandler(n.state, n.blsKey, n.storage, nil)
	n.snapManager = sync.NewSnapshotManager(n.storage, nil)

	return n
}

// garbage is a message no one would build: a table offset far outside its buffer.
var garbage = []byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0}

// FuzzRequest checks every request a node answers, routed as setupRequestHandlers
// routes it. Anyone who can reach the port can send these, without a certificate.
func FuzzRequest(f *testing.F) {
	n := newFuzzNode(f)

	f.Add([]byte{})
	f.Add(garbage)
	for tag := 0; tag < 64; tag++ {
		f.Add([]byte{byte(tag)})
		f.Add(append([]byte{byte(tag)}, make([]byte, 200)...))
	}
	f.Add(network.EncodeSubmitTx(&network.SubmitTxRequest{Body: garbage}))
	f.Add(network.EncodeGetVertexRange(&network.GetVertexRangeRequest{To: 1 << 63}))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			switch {
			case aggregation.IsAttestationRequest(data):
				_, _ = n.attHandler.HandleRequest(nil, data)
			case network.IsClientMessage(data):
				_, _ = n.handleClientMessage(data)
			case sync.IsSnapshotRequest(data):
				_, _ = sync.HandleSnapshotRequest(data, n.snapManager)
			}
		})
	})
}

// FuzzGossip checks every message a mesh peer pushes to a node. Any certificate
// makes a peer.
func FuzzGossip(f *testing.F) {
	n := newFuzzNode(f)

	f.Add([]byte{})
	f.Add(garbage)
	f.Add(network.EncodeGossipTx(nil))
	f.Add(network.EncodeGossipTx(garbage))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { n.handleGossipMessage(&network.Peer{}, data) })
	})
}

// TestMalformedMessagesLeaveNodeServing sends malformed bytes through the real
// transport, as a request and as gossip, and checks the node still answers.
func TestMalformedMessagesLeaveNodeServing(t *testing.T) {
	n := newFuzzNode(t)
	n.setupRequestHandlers()
	n.setupMessageHandlers()
	if err := n.network.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}

	seed := make([]byte, ed25519.SeedSize)
	seed[0] = 1
	attacker, err := network.NewNode(network.Config{PrivateKey: ed25519.NewKeyFromSeed(seed), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("network: %v", err)
	}
	defer attacker.Close()

	if err := attacker.Start(); err != nil {
		t.Fatalf("start attacker: %v", err)
	}

	peer, err := attacker.Connect(n.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	for _, message := range [][]byte{garbage, {0xFF}, {}} {
		_ = attacker.Broadcast(message)

		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		_, _ = peer.Request(ctx, message)
		cancel()
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	resp, err := peer.Request(ctx, network.EncodeHealth())
	if err != nil {
		t.Fatalf("node stopped answering after malformed messages: %v", err)
	}
	if healthy, err := network.DecodeHealthResp(resp); err != nil || !healthy {
		t.Fatalf("health after malformed messages: %v, %v", healthy, err)
	}
}
