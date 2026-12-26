package network

import (
	"sync/atomic"
	"testing"
	"time"
)

// TestGossipNobodyHeardIsNotADuplicate sends a node a message before anything handles
// its messages, then the same one again once something does. The first was lost, so the
// second is not a duplicate: a peer repeats its last vertex precisely for a node that
// missed it.
func TestGossipNobodyHeardIsNotADuplicate(t *testing.T) {
	_, b, toB, _ := newConnectedPair(t)

	message := []byte("the last vertex of a peer")
	if err := toB.Send(message); err != nil {
		t.Fatalf("send: %v", err)
	}
	time.Sleep(settleTime)

	var received atomic.Int64
	b.OnMessage(func(*Peer, []byte) { received.Add(1) })
	for range 2 {
		if err := toB.Send(message); err != nil {
			t.Fatalf("send: %v", err)
		}
	}

	waitFor(t, "the repeated message arrives", func() bool { return received.Load() > 0 })
	time.Sleep(settleTime)
	if got := received.Load(); got != 1 {
		t.Errorf("handled %d times, want once", got)
	}
}
