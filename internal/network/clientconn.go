package network

import (
	"context"
	"fmt"
	"io"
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

	// maxClientPendingBytes caps the memory the requests of all clients may hold. IPs are
	// cheap, IPv6 prefixes above all: the budget of one does not bound what many take.
	maxClientPendingBytes = 512 << 20

	// clientRateBurst is the token-bucket burst size per IP.
	clientRateBurst = 64

	// clientRatePerSecond is the steady-state request rate per IP.
	clientRatePerSecond = 32

	// clientIdleTimeout closes an ephemeral connection after this much silence.
	clientIdleTimeout = 20 * time.Second
)

// gateLimits is what a gate allows.
type gateLimits struct {
	streamsPerIP      int     // streamsPerIP caps the requests of one IP served at once
	pendingBytes      int     // pendingBytes caps the memory the messages of all IPs together may hold
	pendingBytesPerIP int     // pendingBytesPerIP caps the memory the messages of one IP may hold
	rateBurst         float64 // rateBurst is how many requests one IP may send at once
	ratePerSecond     float64 // ratePerSecond is how many requests per second one IP may keep sending
}

// clientLimits is what the clients without a certificate are allowed.
var clientLimits = gateLimits{
	streamsPerIP:      maxClientStreamsPerIP,
	pendingBytes:      maxClientPendingBytes,
	pendingBytesPerIP: maxClientPendingBytesPerIP,
	rateBurst:         clientRateBurst,
	ratePerSecond:     clientRatePerSecond,
}

// refillTime is how long an empty allowance takes to be whole again.
func (l gateLimits) refillTime() time.Duration {
	return time.Duration(l.rateBurst / l.ratePerSecond * float64(time.Second))
}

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
	tokens       float64   // tokens is the current token-bucket allowance
	lastRefill   time.Time // lastRefill is when tokens were last replenished
}

// clientGate enforces ingress limits per source IP.
type clientGate struct {
	limits       gateLimits          // limits is what the gate allows
	mu           sync.Mutex          // mu protects the other fields
	scopes       map[string]*ipScope // scopes maps source IP to its live usage
	pendingBytes int                 // pendingBytes is the memory held by the messages of all IPs
	sweptAt      time.Time           // sweptAt is when the scopes nothing depends on were last dropped
}

// newClientGate creates an ingress gate enforcing limits.
func newClientGate(limits gateLimits) *clientGate {
	return &clientGate{limits: limits, scopes: make(map[string]*ipScope)}
}

// scopeFor returns (creating if needed) the scope for an IP. Caller holds mu.
func (g *clientGate) scopeFor(ip string) *ipScope {
	s := g.scopes[ip]
	if s == nil {
		now := time.Now()
		g.sweep(now)

		s = &ipScope{tokens: g.limits.rateBurst, lastRefill: now}
		g.scopes[ip] = s
	}

	return s
}

// sweep drops the scopes that say nothing a fresh one would not: nothing is open from
// the IP, and its allowance is whole. Dropping one as soon as nothing is open would give
// its whole allowance back to a client that reconnects for each request. Going through
// them all once per refill time is enough to keep only the recent ones. Caller holds mu.
func (g *clientGate) sweep(now time.Time) {
	if now.Sub(g.sweptAt) < g.limits.refillTime() {
		return
	}
	g.sweptAt = now

	for ip, s := range g.scopes {
		s.refill(now, g.limits)
		if s.conns <= 0 && s.streams <= 0 && s.pendingBytes <= 0 && s.tokens >= g.limits.rateBurst {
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

	if s.streams >= g.limits.streamsPerIP {
		return &ResourceLimitError{Resource: "streams-per-ip"}
	}

	if size > g.limits.pendingBytesPerIP {
		return &ResourceLimitError{Resource: "pending-bytes-per-ip"}
	}

	if !s.takeToken(g.limits) {
		return &ResourceLimitError{Resource: "rate-limit-per-ip"}
	}

	s.streams++

	return nil
}

// reserveBytes counts size more bytes held by a message of an IP. It returns a typed
// ResourceLimitError when they exceed the IP's budget, or the one all IPs share.
func (g *clientGate) reserveBytes(ip string, size int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	if s.pendingBytes+size > g.limits.pendingBytesPerIP {
		return &ResourceLimitError{Resource: "pending-bytes-per-ip"}
	}

	if g.pendingBytes+size > g.limits.pendingBytes {
		return &ResourceLimitError{Resource: "pending-bytes"}
	}

	s.pendingBytes += size
	g.pendingBytes += size

	return nil
}

// releaseBytes gives back size bytes reserved by reserveBytes.
func (g *clientGate) releaseBytes(ip string, size int) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s := g.scopes[ip]; s != nil {
		s.pendingBytes -= size
		g.pendingBytes -= size
	}
}

// releaseStream frees the stream slot of a request.
func (g *clientGate) releaseStream(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s := g.scopes[ip]; s != nil {
		s.streams--
	}
}

// read reads the length bytes a message announced, within the byte budget of an IP. They
// count against it until the caller, done with them, calls release.
func (g *clientGate) read(r io.Reader, ip string, length int) (data []byte, release func(), err error) {
	return readCounted(r, length,
		func(size int) error { return g.reserveBytes(ip, size) },
		func(size int) { g.releaseBytes(ip, size) },
	)
}

// refill replenishes the token bucket for the time elapsed since the last refill.
func (s *ipScope) refill(now time.Time, limits gateLimits) {
	elapsed := now.Sub(s.lastRefill).Seconds()
	s.lastRefill = now
	s.tokens = min(s.tokens+elapsed*limits.ratePerSecond, limits.rateBurst)
}

// takeToken refills the bucket and consumes one token. It returns false when the bucket
// is empty.
func (s *ipScope) takeToken(limits gateLimits) bool {
	s.refill(time.Now(), limits)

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

	defer n.clientGate.releaseStream(ip)

	data, release, err := n.clientGate.read(stream, ip, length)
	if err != nil {
		logger.Debug("client request abandoned", "ip", ip, "reason", err)
		return
	}
	defer release()

	response, err := n.callOnRequest(nil, data)
	if err != nil {
		return
	}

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
