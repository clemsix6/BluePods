package network

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestClientGateConnCapRejectsExcess(t *testing.T) {
	g := newClientGate(clientLimits)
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

// TestClientGateRateLimiterThrottles checks an IP is slowed down once its burst is
// spent, whether it keeps one connection or opens a new one for each request.
func TestClientGateRateLimiterThrottles(t *testing.T) {
	const ip = "10.0.0.3"

	for name, reconnects := range map[string]bool{"one connection": false, "a connection per request": true} {
		t.Run(name, func(t *testing.T) {
			g := newClientGate(clientLimits)
			if !reconnects {
				if err := g.admitConn(ip); err != nil {
					t.Fatalf("admit connection: %v", err)
				}
			}

			request := func() error {
				if reconnects {
					if err := g.admitConn(ip); err != nil {
						t.Fatalf("admit connection: %v", err)
					}
					defer g.releaseConn(ip)
				}

				err := g.admitStream(ip, 0)
				if err == nil {
					g.releaseStream(ip)
				}

				return err
			}

			for i := range clientRateBurst {
				if err := request(); err != nil {
					t.Fatalf("burst request %d throttled early: %v", i, err)
				}
			}

			var limitErr *ResourceLimitError
			if err := request(); !errors.As(err, &limitErr) || limitErr.Resource != "rate-limit-per-ip" {
				t.Fatalf("expected rate-limit-per-ip error after the burst, got %v", err)
			}

			g.scopes[ip].lastRefill = time.Now().Add(-time.Second)
			if err := request(); err != nil {
				t.Fatalf("still throttled a second later: %v", err)
			}
		})
	}
}

func TestClientGatePendingBytesCap(t *testing.T) {
	g := newClientGate(clientLimits)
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

	g.releaseBytes(ip, maxClientPendingBytesPerIP)
	if err := g.reserveBytes(ip, maxClientPendingBytesPerIP); err != nil {
		t.Fatalf("reserve once the request has ended: %v", err)
	}
}

// TestClientGateTotalPendingBytesCap checks the memory all IPs hold together is bounded,
// and that what one gives back serves the others.
func TestClientGateTotalPendingBytesCap(t *testing.T) {
	g := newClientGate(clientLimits)

	full := maxClientPendingBytes / maxClientPendingBytesPerIP
	for i := range full {
		if err := g.reserveBytes(fmt.Sprint(i), maxClientPendingBytesPerIP); err != nil {
			t.Fatalf("IP %d: %v", i, err)
		}
	}

	var limitErr *ResourceLimitError
	if err := g.reserveBytes("one more", 1); !errors.As(err, &limitErr) || limitErr.Resource != "pending-bytes" {
		t.Fatalf("one byte above the total: expected pending-bytes error, got %v", err)
	}

	g.releaseBytes("0", 1)
	if err := g.reserveBytes("one more", 1); err != nil {
		t.Fatalf("reserve what another gave back: %v", err)
	}
}

// TestClientGateForgetsAnIdleIP checks nothing is kept for an IP once its connection
// and its last request have both ended, whichever ends first, and its allowance is whole
// again. The arrival of another IP is what clears the ones to forget.
func TestClientGateForgetsAnIdleIP(t *testing.T) {
	const ip = "10.0.0.6"

	endConn := func(g *clientGate) { g.releaseConn(ip) }
	endStream := func(g *clientGate) { g.releaseBytes(ip, 100); g.releaseStream(ip) }

	for name, ends := range map[string][]func(*clientGate){
		"request first":    {endStream, endConn},
		"connection first": {endConn, endStream},
	} {
		t.Run(name, func(t *testing.T) {
			g := newClientGate(clientLimits)
			for _, err := range []error{g.admitConn(ip), g.admitStream(ip, 100), g.reserveBytes(ip, 100)} {
				if err != nil {
					t.Fatalf("admit: %v", err)
				}
			}

			// remembered reports whether the IP is still known that long after
			// its allowance ran out, once another IP has arrived.
			remembered := func(since time.Duration) bool {
				g.sweptAt = time.Now().Add(-clientLimits.refillTime())
				if s := g.scopes[ip]; s != nil {
					s.tokens, s.lastRefill = 0, time.Now().Add(-since)
				}
				g.scopeFor("10.0.0.7")
				delete(g.scopes, "10.0.0.7")

				return g.scopes[ip] != nil
			}

			ends[0](g)
			if !remembered(clientLimits.refillTime()) {
				t.Fatal("forgotten while something is still open")
			}

			ends[1](g)
			if !remembered(0) {
				t.Fatal("forgotten with a request still counted against its allowance")
			}
			if remembered(clientLimits.refillTime()) {
				t.Fatal("still remembered with nothing open and its allowance whole")
			}
		})
	}
}

// TestClientIP_CountsAnIPv6PrefixAsOne checks a client is counted by what it is given,
// which is one address in IPv4 and a whole prefix in IPv6: counted by address, a client
// would have as many allowances as it likes.
func TestClientIP_CountsAnIPv6PrefixAsOne(t *testing.T) {
	ip := func(addr string) string { return clientIP(&net.UDPAddr{IP: net.ParseIP(addr), Port: 1}) }

	for _, tc := range []struct {
		a, b string // a and b are the two addresses compared
		same bool   // same is whether they count as one client
	}{
		{"2001:db8:1:2::1", "2001:db8:1:2:ffff:ffff:ffff:ffff", true},
		{"2001:db8:1:2::1", "2001:db8:1:3::1", false},
		{"192.0.2.1", "192.0.2.1", true},
		{"192.0.2.1", "192.0.2.2", false},
		{"192.0.2.1", "::ffff:192.0.2.1", true},
		{"::ffff:192.0.2.1", "::ffff:192.0.2.2", false},
	} {
		if got := ip(tc.a) == ip(tc.b); got != tc.same {
			t.Errorf("%s and %s count as one client: %v, want %v", tc.a, tc.b, got, tc.same)
		}
	}
}

func TestClientGateStreamCap(t *testing.T) {
	g := newClientGate(clientLimits)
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
