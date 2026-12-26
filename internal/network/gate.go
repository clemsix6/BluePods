package network

import (
	"fmt"
	"io"
	"sync"
	"time"
)

// gateLimits is what a gate allows. An IP has its whole cap only while the others leave the
// total free: see shareOf.
type gateLimits struct {
	connsPerIP        int     // connsPerIP caps the connections of one IP, for a gate that counts them
	streamsPerIP      int     // streamsPerIP caps the requests of one IP served at once
	arrivals          int     // arrivals caps the messages of all IPs together still arriving
	arrivalsPerIP     int     // arrivalsPerIP caps those of one IP
	pendingBytes      int     // pendingBytes caps what the messages in flight of all IPs together may weigh
	pendingBytesPerIP int     // pendingBytesPerIP caps what those of one IP may weigh
	rateBurst         float64 // rateBurst is how many requests one IP may send at once
	ratePerSecond     float64 // ratePerSecond is how many requests per second one IP may keep sending
}

// refillTime is how long an empty allowance takes to be whole again.
func (l gateLimits) refillTime() time.Duration {
	return time.Duration(l.rateBurst / l.ratePerSecond * float64(time.Second))
}

// shareOf returns how much one IP may take of a total when the other IPs hold others: its
// own cap, shrinking as the total is used up. With a fixed cap, a few IPs would take the
// whole total and leave nothing to anyone else, and IPs are cheap.
func shareOf(perIP, total, others int) int {
	return perIP * max(total-others, 0) / total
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
	arrivals     int       // arrivals is the number of messages still arriving
	pendingBytes int       // pendingBytes is what the messages in flight weigh
	tokens       float64   // tokens is the current token-bucket allowance
	lastRefill   time.Time // lastRefill is when tokens were last replenished
}

// clientGate enforces ingress limits per source IP.
type clientGate struct {
	limits       gateLimits          // limits is what the gate allows
	mu           sync.Mutex          // mu protects the other fields
	scopes       map[string]*ipScope // scopes maps source IP to its live usage
	arrivals     int                 // arrivals is the number of messages of all IPs still arriving
	pendingBytes int                 // pendingBytes is what the messages in flight of all IPs weigh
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
		if s.idle() && s.tokens >= g.limits.rateBurst {
			delete(g.scopes, ip)
		}
	}
}

// idle reports whether nothing is open from the IP.
func (s *ipScope) idle() bool {
	return s.conns <= 0 && s.streams <= 0 && s.arrivals <= 0 && s.pendingBytes <= 0
}

// admitConn reserves a connection slot for an IP.
// It returns a ResourceLimitError when the per-IP connection cap is reached.
func (g *clientGate) admitConn(ip string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	if s.conns >= g.limits.connsPerIP {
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

// admitArrival counts one more message of an IP as arriving, until endArrival. It is
// called before anything is done for the message: opening a stream costs its sender a few
// bytes, and one packet opens thousands of them. It returns a typed ResourceLimitError
// when the IP has too many already; its connection is then to be closed, since a stream
// that is refused but never ended by its sender would stay open.
func (g *clientGate) admitArrival(ip string) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	if s.arrivals >= shareOf(g.limits.arrivalsPerIP, g.limits.arrivals, g.arrivals-s.arrivals) {
		return &ResourceLimitError{Resource: "arrivals-per-ip"}
	}

	s.arrivals++
	g.arrivals++

	return nil
}

// endArrival frees the slot of a message that has arrived, or was given up.
func (g *clientGate) endArrival(ip string) {
	g.mu.Lock()
	defer g.mu.Unlock()

	if s := g.scopes[ip]; s != nil {
		s.arrivals--
		g.arrivals--
	}
}

// admitStream reserves a stream slot for an IP, for a request announcing size bytes,
// and consumes one rate-limiter token. It returns a typed ResourceLimitError when a cap
// or the rate limit is exceeded, or when the request could never fit in the byte budget.
//
// The announced bytes are not counted: four bytes would otherwise fill the budget every
// client behind the same IP shares. reserveBytes counts those that arrive.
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

// reserveBytes counts size more bytes that arrived for a message of an IP. It returns a
// typed ResourceLimitError when they exceed the IP's share of the budget.
func (g *clientGate) reserveBytes(ip string, size int) error {
	g.mu.Lock()
	defer g.mu.Unlock()

	s := g.scopeFor(ip)
	share := shareOf(g.limits.pendingBytesPerIP, g.limits.pendingBytes, g.pendingBytes-s.pendingBytes)
	if s.pendingBytes+size > share {
		return &ResourceLimitError{Resource: "pending-bytes-per-ip"}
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

// readRequest reads one request within the limits of an IP. The caller calls release when
// the request is served.
func (g *clientGate) readRequest(r io.Reader, ip string) (data []byte, release func(), err error) {
	length, err := readLength(r)
	if err != nil {
		return nil, nil, err
	}

	if err := g.admitStream(ip, length); err != nil {
		return nil, nil, err
	}

	data, releaseBytes, err := g.read(r, ip, length)
	if err != nil {
		g.releaseStream(ip)
		return nil, nil, err
	}

	return data, func() { releaseBytes(); g.releaseStream(ip) }, nil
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
