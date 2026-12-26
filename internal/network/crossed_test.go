package network

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/events"
)

// settleTime is how long a test waits for something that must not happen, well above
// what a connection takes to end on both sides.
const settleTime = 300 * time.Millisecond

// newWatchedNode creates a node, to be started by the test, and counts in lost the peers
// it considers gone.
func newWatchedNode(t *testing.T, cfg Config) (n *Node, lost *atomic.Int64) {
	t.Helper()

	n, err := NewNode(cfg)
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	t.Cleanup(func() { n.Close() })

	lost = new(atomic.Int64)
	n.OnDisconnect(func(*Peer) { lost.Add(1) })

	return n, lost
}

// waitFor waits for a condition, and fails the test when it never comes.
func waitFor(t *testing.T, what string, met func() bool) {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); !met(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("never happened: %s", what)
		}
	}
}

// requireTalking checks each node holds the other as its one peer, and that a message
// sent through it arrives.
func requireTalking(t *testing.T, a, b *Node) {
	t.Helper()

	for _, way := range []struct{ from, to *Node }{{a, b}, {b, a}} {
		if got := way.from.ConnectedPeers(); got != 1 {
			t.Fatalf("%d peers, want 1", got)
		}

		peer := way.from.GetPeer(way.to.PublicKey())
		if peer == nil {
			t.Fatal("the peer is gone although a connection with it lives")
		}

		var received atomic.Bool
		way.to.OnMessage(func(*Peer, []byte) { received.Store(true) })
		if err := peer.Send(fmt.Appendf(nil, "message %d", time.Now().UnixNano())); err != nil {
			t.Fatalf("send: %v", err)
		}
		waitFor(t, "the message arrives", received.Load)
	}
}

// TestCrossedConnections_LosingOneKeepsThePeer has two nodes dial each other, as nodes
// that start together do, then ends one of the two connections. The other one still
// links them: neither node may consider the other gone.
func TestCrossedConnections_LosingOneKeepsThePeer(t *testing.T) {
	for name, endsFirst := range map[string]bool{"the first one ends": true, "the second one ends": false} {
		t.Run(name, func(t *testing.T) {
			a, lostByA := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
			b, lostByB := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
			logs := captureEvents(t)
			for _, n := range []*Node{a, b} {
				if err := n.Start(); err != nil {
					t.Fatalf("start: %v", err)
				}
			}

			first, err := a.Connect(b.Addr())
			if err != nil {
				t.Fatalf("a dials b: %v", err)
			}
			waitFor(t, "b knows a", func() bool { return b.GetPeer(a.PublicKey()) != nil })
			accepted := b.GetPeer(a.PublicKey())

			second, err := b.Connect(a.Addr())
			if err != nil {
				t.Fatalf("b dials a: %v", err)
			}
			waitFor(t, "a took the second connection", func() bool { return a.GetPeer(b.PublicKey()) != first })
			if accepted == second {
				t.Fatal("the nodes share one connection, nothing is crossed")
			}
			requireTalking(t, a, b)

			ending := second.conn
			if endsFirst {
				ending = first.conn
			}
			ending.CloseWithError(0, "test")
			time.Sleep(settleTime)

			requireTalking(t, a, b)
			if lostByA.Load()+lostByB.Load() != 0 {
				t.Fatalf("a lost its peer %d times and b %d times, neither was gone", lostByA.Load(), lostByB.Load())
			}

			// One node found, on each side, whatever the number of connections.
			if got := len(eventsNamed(t, logs, events.EvPeerConnected)); got != 2 {
				t.Fatalf("%d %s events, want one per node", got, events.EvPeerConnected)
			}
		})
	}
}

// TestRestartedPeer_OutlivesItsOldConnection stops a node without a word, as a crash
// does, and brings it back before the other noticed. When the old connection times out,
// the returned node must still be there.
func TestRestartedPeer_OutlivesItsOldConnection(t *testing.T) {
	const idle = time.Second

	key := generateTestKey(t)
	crashed, _ := newWatchedNode(t, Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	survivor, lost := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	for _, n := range []*Node{crashed, survivor} {
		n.quicConfig = &quic.Config{MaxIdleTimeout: idle, KeepAlivePeriod: idle / 4}
		if err := n.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
	}

	if _, err := crashed.Connect(survivor.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	waitFor(t, "the survivor knows its peer", func() bool { return survivor.ConnectedPeers() == 1 })
	old := survivor.GetPeer(crashed.PublicKey())

	crashed.transport.Conn.Close()

	returned, _ := newWatchedNode(t, Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	returned.quicConfig = &quic.Config{MaxIdleTimeout: 10 * idle, KeepAlivePeriod: idle / 4}
	if err := returned.Start(); err != nil {
		t.Fatalf("restart: %v", err)
	}
	if _, err := returned.Connect(survivor.Addr()); err != nil {
		t.Fatalf("connect again: %v", err)
	}
	waitFor(t, "the survivor took the new connection", func() bool { return survivor.GetPeer(returned.PublicKey()) != old })

	select {
	case <-old.conn.Context().Done():
	case <-time.After(5 * idle):
		t.Fatal("the old connection never ended")
	}
	time.Sleep(settleTime)

	requireTalking(t, survivor, returned)
	if lost.Load() != 0 {
		t.Fatal("the end of the old connection was taken for the loss of the peer")
	}
}

// TestRepeatedDials_KeepOneConnection has a node dial the same peer again and again. The
// peer may not hold a connection for each: one stays, the same for both sides, and nobody
// counts as gone on the way.
func TestRepeatedDials_KeepOneConnection(t *testing.T) {
	a, lostByA := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	b, lostByB := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	for _, n := range []*Node{a, b} {
		if err := n.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
	}

	var links []*Peer
	for range 5 {
		link, err := a.Connect(b.Addr())
		if err != nil {
			t.Fatalf("dial: %v", err)
		}
		links = append(links, link)
	}

	alive := func() (count int) {
		for _, link := range links {
			if link.conn.Context().Err() == nil {
				count++
			}
		}

		return count
	}
	waitFor(t, "a single connection stays", func() bool { return alive() == 1 })
	time.Sleep(settleTime)

	if got := alive(); got != 1 {
		t.Fatalf("%d connections stay, want 1", got)
	}
	requireTalking(t, a, b)
	if lostByA.Load()+lostByB.Load() != 0 {
		t.Fatalf("a lost its peer %d times and b %d times, neither was gone", lostByA.Load(), lostByB.Load())
	}
}

// dialUnrecorded connects a to b once more without a taking note of it yet, and waits until
// b has closed the connection this one replaces.
//
// b must have recorded the first connection before the second is opened: it takes each one
// on its own, so it could otherwise record them in the opposite order and keep the first.
func dialUnrecorded(t *testing.T, a, b *Node, replaced *Peer) *quic.Conn {
	t.Helper()

	waitFor(t, "b has the first connection", func() bool { return b.GetPeer(a.PublicKey()) != nil })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	conn, err := a.transport.Dial(ctx, b.transport.Conn.LocalAddr(), a.tlsConfig, a.quicConfig)
	if err != nil {
		t.Fatalf("dial again: %v", err)
	}

	select {
	case <-replaced.conn.Context().Done():
	case <-ctx.Done():
		t.Fatal("the first connection was never replaced")
	}

	return conn
}

// TestReplacedConnection_EndsBeforeTheNewOneIsRecorded has a node dial a peer again, and
// learn that the first connection ended before it took note of the second. The peer never
// left: it may not be counted as gone.
func TestReplacedConnection_EndsBeforeTheNewOneIsRecorded(t *testing.T) {
	a, lostByA := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	b, lostByB := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	logs := captureEvents(t)
	for _, n := range []*Node{a, b} {
		if err := n.Start(); err != nil {
			t.Fatalf("start: %v", err)
		}
	}

	first, err := a.Connect(b.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	conn := dialUnrecorded(t, a, b, first)
	time.Sleep(settleTime)

	if _, err := a.setupPeer(conn, b.Addr(), true); err != nil {
		t.Fatalf("record the second connection: %v", err)
	}
	time.Sleep(settleTime)

	requireTalking(t, a, b)
	if lostByA.Load()+lostByB.Load() != 0 {
		t.Fatalf("a lost its peer %d times and b %d times, neither was gone", lostByA.Load(), lostByB.Load())
	}
	if got := len(eventsNamed(t, logs, events.EvPeerConnected)); got != 2 {
		t.Fatalf("%d %s events, want one per node", got, events.EvPeerConnected)
	}
}

// TestReplacedConnection_WithoutANewOneIsALoss checks a node told that its connection was
// replaced, and that never sees another, counts the peer as gone and looks for it.
func TestReplacedConnection_WithoutANewOneIsALoss(t *testing.T) {
	a, lost := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: 20 * time.Millisecond})
	b := startTestNode(t)
	if err := a.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	first, err := a.Connect(b.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	dialUnrecorded(t, a, b, first).CloseWithError(0, "the caller gave up")

	waitFor(t, "the loss is seen", func() bool { return lost.Load() == 1 })
	waitFor(t, "the peer is found again", func() bool { return a.GetPeer(b.PublicKey()) != nil })
	waitFor(t, "b has it too", func() bool { return b.GetPeer(a.PublicKey()) != nil })
	requireTalking(t, a, b)
}

// TestReplacedConnection_TheOlderOneStays has a peer record two connections in the opposite
// order to the one they were opened in, and so keep the older. The node that opened them
// must use that one at once.
func TestReplacedConnection_TheOlderOneStays(t *testing.T) {
	a, lost := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	b, _ := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err := a.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	// b listens, and the test decides when it takes each connection.
	listener, err := b.transport.Listen(b.tlsConfig, b.quicConfig)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	b.listener = listener

	var accepted []*quic.Conn
	for range 2 {
		if _, err := a.Connect(b.Addr()); err != nil {
			t.Fatalf("connect: %v", err)
		}
		conn, err := listener.Accept(context.Background())
		if err != nil {
			t.Fatalf("accept: %v", err)
		}
		accepted = append(accepted, conn)
	}

	newer := a.GetPeer(b.PublicKey())
	b.handleIncoming(accepted[1])
	b.handleIncoming(accepted[0])
	<-newer.conn.Context().Done()
	time.Sleep(settleTime)

	requireTalking(t, a, b)
	if lost.Load() != 0 {
		t.Fatal("the peer counts as gone although a connection with it lives")
	}
}
