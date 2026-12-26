package network

import (
	"errors"
	"fmt"
	"net"
	"testing"
	"time"
)

func TestClientGateConnCapRejectsExcess(t *testing.T) {
	g := newClientGate(testClientLimits)
	ip := "10.0.0.1"

	for i := 0; i < testClientLimits.connsPerIP; i++ {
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

// testClientLimits is what clients are allowed by default.
var testClientLimits = clientLimits(defaultClientsPerIP)

// TestClientGateRateLimiterThrottles checks an IP is slowed down once its burst is
// spent, whether it keeps one connection or opens a new one for each request.
func TestClientGateRateLimiterThrottles(t *testing.T) {
	const ip = "10.0.0.3"

	for name, reconnects := range map[string]bool{"one connection": false, "a connection per request": true} {
		t.Run(name, func(t *testing.T) {
			g := newClientGate(testClientLimits)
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

			for i := range int(testClientLimits.rateBurst) {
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
	g := newClientGate(testClientLimits)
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

// TestGate_SharesItsTotals checks, for the clients and for the guests, that the total is
// never exceeded, and that as many IPs as would use it up with a fixed cap, each taking all
// it can, leave room to one more. What is given back serves again.
func TestGate_SharesItsTotals(t *testing.T) {
	const piece = 64 << 10

	for name, limits := range map[string]gateLimits{"clients": testClientLimits, "guests": guestLimits} {
		g := newClientGate(limits)

		t.Run(name+" bytes", func(t *testing.T) {
			requireShared(t, limits.pendingBytesPerIP/piece, limits.pendingBytes/piece,
				func(ip string) bool { return g.reserveBytes(ip, piece) == nil },
				func(ip string) { g.releaseBytes(ip, piece) })
		})
		t.Run(name+" arrivals", func(t *testing.T) {
			requireShared(t, limits.arrivalsPerIP, limits.arrivals,
				func(ip string) bool { return g.admitArrival(ip) == nil }, g.endArrival)
		})
	}
}

// requireShared checks a resource of a gate is shared: perIP is what an IP alone may take,
// total what all may, and take and giveBack move one unit.
func requireShared(t *testing.T, perIP, total int, take func(ip string) bool, giveBack func(ip string)) {
	t.Helper()

	takeAll := func(ip string) (held int) {
		for held <= total && take(ip) {
			held++
		}

		return held
	}

	held := map[string]int{"0": takeAll("0")}
	if held["0"] != perIP {
		t.Fatalf("alone, an IP takes %d, want %d", held["0"], perIP)
	}

	sum := perIP
	for i := 1; i < total/perIP; i++ {
		ip := fmt.Sprint(i)
		held[ip] = takeAll(ip)
		sum += held[ip]
	}

	late := takeAll("late")
	if sum+late > total {
		t.Fatalf("%d taken in all, more than %d", sum+late, total)
	}
	if late == 0 {
		t.Fatalf("%d IPs leave nothing to one more", len(held))
	}

	for ip, count := range held {
		for range count {
			giveBack(ip)
		}
	}
	if got := late + takeAll("late"); got != perIP {
		t.Fatalf("alone again, an IP takes %d, want %d", got, perIP)
	}
}

// TestClientGateForgetsAnIdleIP checks nothing is kept for an IP once whatever it had open
// has ended and its allowance is whole again, and not before. The arrival of another IP is
// what clears the ones to forget.
func TestClientGateForgetsAnIdleIP(t *testing.T) {
	const ip = "10.0.0.6"

	for name, open := range map[string]struct {
		begin func(*clientGate) error // begin opens something from the IP
		end   func(*clientGate)       // end closes it
	}{
		"a connection": {
			func(g *clientGate) error { return g.admitConn(ip) }, func(g *clientGate) { g.releaseConn(ip) }},
		"a request": {
			func(g *clientGate) error { return g.admitStream(ip, 100) }, func(g *clientGate) { g.releaseStream(ip) }},
		"a message that arrives": {
			func(g *clientGate) error { return g.admitArrival(ip) }, func(g *clientGate) { g.endArrival(ip) }},
		"bytes": {
			func(g *clientGate) error { return g.reserveBytes(ip, 100) }, func(g *clientGate) { g.releaseBytes(ip, 100) }},
	} {
		t.Run(name, func(t *testing.T) {
			g := newClientGate(testClientLimits)
			if err := open.begin(g); err != nil {
				t.Fatalf("open: %v", err)
			}

			// remembered reports whether the IP is still known that long after
			// its allowance ran out, once another IP has arrived.
			remembered := func(since time.Duration) bool {
				g.sweptAt = time.Now().Add(-testClientLimits.refillTime())
				if s := g.scopes[ip]; s != nil {
					s.tokens, s.lastRefill = 0, time.Now().Add(-since)
				}
				g.scopeFor("10.0.0.7")
				delete(g.scopes, "10.0.0.7")

				return g.scopes[ip] != nil
			}

			if !remembered(testClientLimits.refillTime()) {
				t.Fatal("forgotten while something is still open")
			}

			open.end(g)
			if !remembered(0) {
				t.Fatal("forgotten with a request still counted against its allowance")
			}
			if remembered(testClientLimits.refillTime()) {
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
	g := newClientGate(testClientLimits)
	ip := "10.0.0.5"

	// Raise the rate burst out of the way by admitting up to the stream cap;
	// each admit consumes one token, and the stream cap is below the burst.
	for i := 0; i < testClientLimits.streamsPerIP; i++ {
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

// TestClientLimits_FollowTheClientsExpected checks an IP may send requests in proportion to
// the clients it may have connected, and that no setting gives one IP more than all share.
func TestClientLimits_FollowTheClientsExpected(t *testing.T) {
	one := clientLimits(1)

	for _, clients := range []int{defaultClientsPerIP, 500, 1 << 20} {
		limits := clientLimits(clients)
		if limits.connsPerIP != clients || limits.streamsPerIP != clients*one.streamsPerIP ||
			limits.rateBurst != float64(clients)*one.rateBurst || limits.ratePerSecond != float64(clients)*one.ratePerSecond {
			t.Errorf("%d clients per IP: %+v is not %d times %+v", clients, limits, clients, one)
		}

		if limits.arrivalsPerIP > limits.arrivals || limits.pendingBytesPerIP > limits.pendingBytes {
			t.Errorf("%d clients per IP: one IP may take more than all share: %+v", clients, limits)
		}
	}
}
