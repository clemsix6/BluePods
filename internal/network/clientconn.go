package network

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"sync"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/logger"
)

const (
	// maxClientConnsPerIP caps concurrent ephemeral connections from one IP.
	maxClientConnsPerIP = 16

	// maxClientStreamsPerIP caps concurrent in-flight request streams per IP.
	maxClientStreamsPerIP = 64

	// maxClientPendingBytesPerIP caps the memory the requests of one IP may hold.
	maxClientPendingBytesPerIP = 8 << 20 // 8 MB

	// clientRateBurst is the token-bucket burst size per IP. Several people may share an
	// address, and each wallet asks a few times a second while it follows a transaction.
	clientRateBurst = 256

	// clientRatePerSecond is the steady-state request rate per IP.
	clientRatePerSecond = 128

	// clientBytesPerToken is how many bytes, received or sent, cost an IP as much as one
	// more request. Moving bytes is most of what a client costs, and a request of a few
	// bytes may call for megabytes: counting requests alone would let one IP keep several
	// cores busy.
	clientBytesPerToken = 16 << 10

	// clientRefillTime is how long an empty allowance takes to be whole again.
	clientRefillTime = clientRateBurst * time.Second / clientRatePerSecond

	// clientIdleTimeout closes an ephemeral connection after this much silence.
	clientIdleTimeout = 20 * time.Second
)

// ResourceLimitError indicates that an ingress resource cap was exceeded.
// It is returned before any handler work so abusive clients are cheap to reject.
type ResourceLimitError struct {
	Resource string // Resource names the cap that was hit
}

// Error implements the error interface.
func (e *ResourceLimitError) Error() string {
	return fmt.Sprintf("resource limit exceeded: %s", e.Resource)
}

// ipScope tracks the live resource usage and rate state for one source IP.
type ipScope struct {
	conns        int       // conns is the number of live connections from this IP
	streams      int       // streams is the number of in-flight request streams
	pendingBytes int       // pendingBytes is the memory held by requests in flight
	tokens       float64   // tokens is the current token-bucket allowance, below zero for an IP in debt
	lastRefill   time.Time // lastRefill is when tokens were last replenished
}

// clientGate enforces per-IP ingress limits for ephemeral client connections.
type clientGate struct {
	mu      sync.Mutex          // mu protects the other fields
	scopes  map[string]*ipScope // scopes maps source IP to its live usage
	sweptAt time.Time           // sweptAt is when the scopes nothing depends on were last dropped
}

// newClientGate creates a per-IP ingress gate.
func newClientGate() *clientGate {
	return &clientGate{scopes: make(map[string]*ipScope)}
}

// scopeFor returns (creating if needed) the scope for an IP. Caller holds mu.
func (g *clientGate) scopeFor(ip string) *ipScope {
	s := g.scopes[ip]
	if s == nil {
		now := time.Now()
		g.sweep(now)

		s = &ipScope{tokens: clientRateBurst, lastRefill: now}
		g.scopes[ip] = s
	}

	return s
}

// sweep drops the scopes that say nothing a fresh one would not: nothing is open from
// the IP, and its allowance is whole. Dropping one as soon as nothing is open would give
// its whole allowance back to a client that reconnects for each request. Going through
// them all once per refill time is enough to keep only the recent ones. Caller holds mu.
func (g *clientGate) sweep(now time.Time) {
	if now.Sub(g.sweptAt) < clientRefillTime {
		return
	}
	g.sweptAt = now

	for ip, s := range g.scopes {
		s.refill(now)
		if s.conns <= 0 && s.streams <= 0 && s.tokens >= clientRateBurst {
			delete(g.scopes, ip)
		}
	}
}

// admitConn reserves a connection slot for an IP.
// It returns a ResourceLimitError when the per-IP connection cap is reached.
func (g *clientGate) admitConn(ip string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	if s.conns >= maxClientConnsPerIP {
		return &ResourceLimitError{Resource: "connections-per-ip"}
	}

	s.conns++

	return nil
}

// releaseConn frees a connection slot.
func (g *clientGate) releaseConn(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s := g.scopes[ip]; s != nil {
		s.conns--
	}
}

// admitStream reserves a stream slot for an IP, for a request announcing size bytes,
// and consumes one rate-limiter token. It returns a typed ResourceLimitError when a cap
// or the rate limit is exceeded, or when the request could never fit in the byte budget.
//
// The announced bytes are not counted: four bytes would otherwise fill the budget every
// client behind the same IP shares. reserveBytes counts those the request really holds.
func (g *clientGate) admitStream(ip string, size int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)

	if s.streams >= maxClientStreamsPerIP {
		return &ResourceLimitError{Resource: "streams-per-ip"}
	}

	if size > maxClientPendingBytesPerIP {
		return &ResourceLimitError{Resource: "pending-bytes-per-ip"}
	}

	if !s.takeToken() {
		return &ResourceLimitError{Resource: "rate-limit-per-ip"}
	}

	s.streams++

	return nil
}

// reserveBytes counts size more bytes held by a request of an IP, and makes the IP pay for
// them. It returns a typed ResourceLimitError when they exceed the IP's budget.
func (g *clientGate) reserveBytes(ip string, size int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	if s.pendingBytes+size > maxClientPendingBytesPerIP {
		return &ResourceLimitError{Resource: "pending-bytes-per-ip"}
	}

	s.pendingBytes += size
	s.chargeBytes(size)

	return nil
}

// chargeBytes makes an IP pay for the size bytes of an answer.
func (g *clientGate) chargeBytes(ip string, size int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.scopeFor(ip).chargeBytes(size)
}

// releaseStream frees the stream slot of a request and the bytes it had reserved.
func (g *clientGate) releaseStream(ip string, reserved int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s := g.scopes[ip]; s != nil {
		s.streams--
		s.pendingBytes -= reserved
	}
}

// chargeBytes takes from the token bucket what size bytes cost. It may leave the IP in
// debt: what is under way goes on, and its next requests wait until the debt is paid.
func (s *ipScope) chargeBytes(size int) {
	s.refill(time.Now())
	s.tokens -= float64(size) / clientBytesPerToken
}

// refill replenishes the token bucket for the time elapsed since the last refill.
func (s *ipScope) refill(now time.Time) {
	elapsed := now.Sub(s.lastRefill).Seconds()
	s.lastRefill = now
	s.tokens = min(s.tokens+elapsed*clientRatePerSecond, clientRateBurst)
}

// takeToken refills the bucket and consumes one token. It returns false when the bucket
// is empty.
func (s *ipScope) takeToken() bool {
	s.refill(time.Now())

	if s.tokens < 1 {
		return false
	}

	s.tokens--

	return true
}

// handleClientConn serves an ephemeral, untrusted client connection.
// The connection is never added to the peer mesh, never reconnected, and is
// closed when idle. Each request stream passes the per-IP gates before any
// handler work. The Retry round-trip (VerifySourceAddress on the transport)
// has already validated the source address by the time this runs.
func (n *Node) handleClientConn(conn *quic.Conn) {
	ip := clientIP(conn.RemoteAddr())

	if err := n.clientGate.admitConn(ip); err != nil {
		conn.CloseWithError(2, err.Error())
		return
	}
	defer n.clientGate.releaseConn(ip)

	logger.Debug("client connection accepted", "ip", ip)

	for {
		ctx, cancel := context.WithTimeout(n.ctx, clientIdleTimeout)
		stream, err := conn.AcceptStream(ctx)
		cancel()

		if err != nil {
			conn.CloseWithError(0, "idle")
			return
		}

		go n.serveClientStream(ip, stream)
	}
}

// serveClientStream passes a request through the per-IP gates, reads it, dispatches it
// through the request handler, and writes the response. A request is refused as soon as
// a gate says so, whatever is left to read of it.
func (n *Node) serveClientStream(ip string, stream *quic.Stream) {
	defer releaseStream(stream)

	stream.SetReadDeadline(time.Now().Add(clientIdleTimeout))

	length, err := readLength(stream)
	if err != nil {
		return
	}

	if err := n.clientGate.admitStream(ip, length); err != nil {
		logger.Debug("client request rejected", "ip", ip, "reason", err)
		return
	}

	reserved := 0
	defer func() { n.clientGate.releaseStream(ip, reserved) }()

	data, err := readPayload(stream, length, func(size int) error {
		if err := n.clientGate.reserveBytes(ip, size); err != nil {
			return err
		}

		reserved += size

		return nil
	})
	if err != nil {
		logger.Debug("client request abandoned", "ip", ip, "reason", err)
		return
	}

	response, err := n.callOnRequest(nil, data)
	if err != nil {
		return
	}

	n.clientGate.chargeBytes(ip, len(response))

	stream.SetWriteDeadline(time.Now().Add(clientIdleTimeout))
	writeMessage(stream, response)
}

// ipv6ClientPrefix is the length of the prefix an IPv6 client is counted by: the
// smallest one a network is given (RFC 6177), within which it picks its addresses freely.
const ipv6ClientPrefix = 64

// clientIP returns what a client is counted by: its address in IPv4, its prefix in IPv6.
func clientIP(addr net.Addr) string {
	client, err := netip.ParseAddrPort(addr.String())
	if err != nil {
		return addr.String()
	}

	ip := client.Addr().Unmap()
	if ip.Is4() {
		return ip.String()
	}

	prefix, err := ip.WithZone("").Prefix(ipv6ClientPrefix)
	if err != nil {
		return ip.String()
	}

	return prefix.String()
}
