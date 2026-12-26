package network

import (
	"errors"
	"testing"
)

func TestClientGateConnCapRejectsExcess(t *testing.T) {
	g := newClientGate()
	ip := "10.0.0.1"

	for i := 0; i < maxClientConnsPerIP; i++ {
		if err := g.admitConn(ip); err != nil {
			t.Fatalf("admit %d: unexpected error: %v", i, err)
		}
	}

	err := g.admitConn(ip)
	if err == nil {
		t.Fatal("expected the connection cap to reject the excess connection")
	}

	var limitErr *ResourceLimitError
	if !errors.As(err, &limitErr) {
		t.Fatalf("expected *ResourceLimitError, got %T", err)
	}

	if limitErr.Resource != "connections-per-ip" {
		t.Fatalf("unexpected resource: %q", limitErr.Resource)
	}

	// Releasing a slot must let a new connection in again.
	g.releaseConn(ip)
	if err := g.admitConn(ip); err != nil {
		t.Fatalf("admit after release: %v", err)
	}

	// A different IP has its own budget.
	if err := g.admitConn("10.0.0.2"); err != nil {
		t.Fatalf("admit other ip: %v", err)
	}
}

func TestClientGateRateLimiterThrottles(t *testing.T) {
	g := newClientGate()
	ip := "10.0.0.3"

	// Requests come over a connection, which stays open between them.
	if err := g.admitConn(ip); err != nil {
		t.Fatalf("admit connection: %v", err)
	}

	// The burst is consumed without throttling.
	for i := 0; i < clientRateBurst; i++ {
		if err := g.admitStream(ip, 0); err != nil {
			t.Fatalf("burst request %d throttled early: %v", i, err)
		}
		g.releaseStream(ip, 0)
	}

	// The next request, with no time elapsed to refill, must be throttled.
	err := g.admitStream(ip, 0)
	if err == nil {
		t.Fatal("expected the rate limiter to throttle after the burst")
	}

	var limitErr *ResourceLimitError
	if !errors.As(err, &limitErr) || limitErr.Resource != "rate-limit-per-ip" {
		t.Fatalf("expected rate-limit-per-ip error, got %v", err)
	}
}

func TestClientGatePendingBytesCap(t *testing.T) {
	g := newClientGate()
	ip := "10.0.0.4"

	if err := g.admitStream(ip, maxClientPendingBytesPerIP); err != nil {
		t.Fatalf("admit at cap: %v", err)
	}

	if err := g.reserveBytes(ip, maxClientPendingBytesPerIP); err != nil {
		t.Fatalf("reserve up to the cap: %v", err)
	}

	for name, err := range map[string]error{
		"one byte above the cap":         g.reserveBytes(ip, 1),
		"a request that could never fit": g.admitStream(ip, maxClientPendingBytesPerIP+1),
	} {
		var limitErr *ResourceLimitError
		if !errors.As(err, &limitErr) || limitErr.Resource != "pending-bytes-per-ip" {
			t.Fatalf("%s: expected pending-bytes-per-ip error, got %v", name, err)
		}
	}

	g.releaseStream(ip, maxClientPendingBytesPerIP)
	if err := g.reserveBytes(ip, maxClientPendingBytesPerIP); err != nil {
		t.Fatalf("reserve once the request has ended: %v", err)
	}
}

// TestClientGateForgetsAnIdleIP checks nothing is kept for an IP once its connection
// and its last request have both ended, whichever ends first.
func TestClientGateForgetsAnIdleIP(t *testing.T) {
	const ip = "10.0.0.6"

	endConn := func(g *clientGate) { g.releaseConn(ip) }
	endStream := func(g *clientGate) { g.releaseStream(ip, 100) }

	for name, ends := range map[string][]func(*clientGate){
		"request first":    {endStream, endConn},
		"connection first": {endConn, endStream},
	} {
		t.Run(name, func(t *testing.T) {
			g := newClientGate()
			for _, err := range []error{g.admitConn(ip), g.admitStream(ip, 100), g.reserveBytes(ip, 100)} {
				if err != nil {
					t.Fatalf("admit: %v", err)
				}
			}

			ends[0](g)
			if len(g.scopes) != 1 {
				t.Fatal("forgotten while something is still open")
			}

			ends[1](g)
			if len(g.scopes) != 0 {
				t.Fatal("still remembered with nothing open")
			}
		})
	}
}

func TestClientGateStreamCap(t *testing.T) {
	g := newClientGate()
	ip := "10.0.0.5"

	// Raise the rate burst out of the way by admitting up to the stream cap;
	// each admit consumes one token, and the stream cap is below the burst.
	for i := 0; i < maxClientStreamsPerIP; i++ {
		if err := g.admitStream(ip, 0); err != nil {
			t.Fatalf("admit stream %d: %v", i, err)
		}
	}

	err := g.admitStream(ip, 0)
	if err == nil {
		t.Fatal("expected the stream cap to reject the excess stream")
	}

	var limitErr *ResourceLimitError
	if !errors.As(err, &limitErr) || limitErr.Resource != "streams-per-ip" {
		t.Fatalf("expected streams-per-ip error, got %v", err)
	}
}
