package network

import (
	"context"
	"crypto/ed25519"
	"sync"
	"testing"
	"time"
)

// maxSaturatingStreams caps the streams the stall tests open while looking for
// the credit wall. It is derived from the budget rather than fixed, so raising
// maxIncomingUniStreams cannot silently turn these tests into no-ops.
const maxSaturatingStreams = maxIncomingUniStreams + 64

// TestPeerSendDoesNotBlockOnStalledReceiver asserts Peer.Send returns within a
// bounded time once a peer has stopped returning unidirectional-stream credit.
//
// QUIC grants a sender a finite unidirectional-stream credit and returns it only
// as the receiver consumes each stream. A receiver whose readers are stuck
// therefore exhausts that credit, and an unbounded OpenUniStreamSync then waits
// for credit that never comes.
//
// That wait is not a slow send, it is a permanent one, and Send takes it while
// holding the per-peer mutex, so every other sender to that peer queues behind
// it. In the node it wedges the mesh: the consensus liveness loop gossips its own
// vertex while holding roundMu, and the relay path gossips from inside the very
// receive handler that would have freed the credit, so a cycle of nodes each
// waiting on the next one's credit stops producing, committing and answering
// submissions for good.
//
// Send's contract is that a peer it cannot reach looks unreachable rather than
// erroring, so the bound is the fix: the message is dropped and the caller keeps
// running.
func TestPeerSendDoesNotBlockOnStalledReceiver(t *testing.T) {
	receiver, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create receiver: %v", err)
	}

	// A guest that leaves this many messages unfinished would be turned away.
	receiver.SetValidatorPredicate(func(ed25519.PublicKey) bool { return true })

	if err := receiver.Start(); err != nil {
		t.Fatalf("start receiver: %v", err)
	}
	defer receiver.Close()

	sender, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create sender: %v", err)
	}

	if err := sender.Start(); err != nil {
		t.Fatalf("start sender: %v", err)
	}
	defer sender.Close()

	peer, err := sender.Connect(receiver.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	saturateStreamCredit(t, peer)

	// Concurrent sends, off the test goroutine: an unbounded one never comes
	// back, and the test must report that rather than hang to the package timeout.
	//
	// They run together because one caller is not the real case. Broadcast fans
	// one message out to every peer, the liveness loop gossips every 500ms and the
	// relay path gossips per received vertex, so a stalled peer collects a queue.
	// If each waiter first waits out the whole queue ahead of it and only then
	// starts its own bounded attempt, the bound is per-send but the wait is
	// per-queue, and the client submission at the back of it still times out.
	const senders = 6

	done := make(chan struct{})
	go func() {
		defer close(done)

		var wg sync.WaitGroup
		for i := 0; i < senders; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = peer.Send([]byte("vertex"))
			}()
		}
		wg.Wait()
	}()

	bound := sendStreamTimeout + 5*time.Second

	select {
	case <-done:
	case <-time.After(bound):
		t.Fatalf("%d concurrent sends to a peer that stopped returning stream credit did not all return within %v",
			senders, bound)
	}
}

// connectClosedPeer connects to n a peer that accepts no message at all: it grants no
// unidirectional stream, which any peer is free to do. It returns n's side of the
// connection.
func connectClosedPeer(t *testing.T, n *Node) *Peer {
	t.Helper()

	closed := startTestNode(t)
	config := closed.quicConfig.Clone()
	config.MaxIncomingUniStreams = -1

	conn, err := Dial(context.Background(), n.Addr(), closed.tlsConfig, config)
	if err != nil {
		t.Fatalf("connect the closed peer: %v", err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })

	deadline := time.Now().Add(5 * time.Second)
	for n.GetPeer(closed.PublicKey()) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the closed peer never joined the mesh")
		}
		time.Sleep(5 * time.Millisecond)
	}

	return n.GetPeer(closed.PublicKey())
}

// TestGossip_WaitsForNoPeer asserts that a peer accepting no message neither slows the
// caller nor keeps the message from the others. The callers are the production loop, the
// relay and the requests of clients.
func TestGossip_WaitsForNoPeer(t *testing.T) {
	source, listening := startTestNode(t), startTestNode(t)

	received := make(chan string, 2)
	listening.OnMessage(func(_ *Peer, data []byte) { received <- string(data) })
	if _, err := source.Connect(listening.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	connectClosedPeer(t, source)

	sends := map[string]func(data []byte){
		"gossip":    func(data []byte) { source.Gossip(data, 2) },
		"broadcast": func(data []byte) { source.Broadcast(data) },
	}

	for name, send := range sends {
		start := time.Now()
		send([]byte(name))
		if took := time.Since(start); took > sendStreamTimeout/4 {
			t.Errorf("%s took %v because of a peer that accepts nothing", name, took)
		}

		select {
		case got := <-received:
			if got != name {
				t.Errorf("received %q, want %q", got, name)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("the other peer never received the %s", name)
		}
	}
}

// TestGossip_KeepsLittleForAPeerThatAcceptsNothing asserts that what waits for such a
// peer is bounded however much is gossiped, and given up in the end. A guest is given less
// than a validator.
func TestGossip_KeepsLittleForAPeerThatAcceptsNothing(t *testing.T) {
	t.Run("validator", func(t *testing.T) { requireBoundedWait(t, true, maxPendingSends) })
	t.Run("guest", func(t *testing.T) { requireBoundedWait(t, false, maxGuestPendingSends) })
}

// requireBoundedWait gossips to a peer that accepts nothing, a validator or a guest, and
// checks no more than limit messages wait for it, then none.
func requireBoundedWait(t *testing.T, validator bool, limit int64) {
	t.Helper()

	source := startTestNode(t)
	source.SetValidatorPredicate(func(ed25519.PublicKey) bool { return validator })
	peer := connectClosedPeer(t, source)

	for range 3 * maxPendingSends {
		source.Broadcast([]byte("vertex"))
	}

	if waiting := peer.pending.Load(); waiting == 0 || waiting > limit {
		t.Errorf("%d messages wait for the peer, want some and at most %d", waiting, limit)
	}

	deadline := time.Now().Add(sendStreamTimeout + 5*time.Second)
	for peer.pending.Load() > 0 {
		if time.Now().After(deadline) {
			t.Fatalf("%d messages still wait for a peer that accepts nothing", peer.pending.Load())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// saturateStreamCredit opens unidirectional streams to peer until the peer's
// credit runs out, leaving every one of them unconsumed: each carries a length
// prefix promising more bytes than it delivers, so the receiver's reader blocks
// inside the frame and never releases the stream. That is the node's own stalled
// state, where each receive handler is itself waiting on the mesh.
func saturateStreamCredit(t *testing.T, peer *Peer) {
	t.Helper()

	// A prefix promising 255 bytes, followed by one.
	stuck := []byte{0, 0, 0, 255, 'x'}

	for i := 0; i < maxSaturatingStreams; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		stream, err := peer.conn.OpenUniStreamSync(ctx)
		cancel()

		if err != nil {
			return // credit exhausted: the wall the test needs
		}

		if _, err := stream.Write(stuck); err != nil {
			t.Fatalf("write saturating stream %d: %v", i, err)
		}
	}

	t.Fatalf("%d streams never exhausted the peer's credit; the test no longer exercises the block", maxSaturatingStreams)
}
