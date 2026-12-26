package network

import (
	"context"
	"net"
	"net/netip"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/logger"
)

const (
	// defaultClientsPerIP is how many clients one IP may have connected at once, unless the
	// operator says otherwise.
	defaultClientsPerIP = 16

	// streamsPerClient is how many requests an IP may have served at once for each client
	// it may have connected.
	streamsPerClient = 4

	// arrivalsPerClient is the same for the requests still arriving. It is above the
	// requests served at once, so that those in excess are refused one by one rather than
	// with their connection.
	arrivalsPerClient = 16

	// requestBurstPerClient is the same for the requests an IP may send at once.
	requestBurstPerClient = 4

	// requestRatePerClient is the same for those it may keep sending each second.
	requestRatePerClient = 2

	// maxClientArrivals caps the requests of all clients still arriving.
	maxClientArrivals = 16 << 10

	// maxClientPendingBytesPerIP caps what the requests in flight of one IP may weigh.
	maxClientPendingBytesPerIP = 8 << 20 // 8 MB

	// maxClientPendingBytes caps what the requests in flight of all clients may weigh. IPs
	// are cheap, IPv6 prefixes above all: the budget of one does not bound what many take.
	maxClientPendingBytes = 512 << 20

	// clientIdleTimeout closes an ephemeral connection after this much silence.
	clientIdleTimeout = 20 * time.Second

	// refusedCode is the QUIC application error code of a connection this node turns away.
	refusedCode quic.ApplicationErrorCode = 2
)

// clientLimits returns what the clients without a certificate are allowed when one IP may
// have perIP of them connected. Its requests are counted by the same number: an address
// shared by many people, as mobile operators do, needs more of both. What all IPs share
// stays the same.
func clientLimits(perIP int) gateLimits {
	return gateLimits{
		connsPerIP:        perIP,
		streamsPerIP:      perIP * streamsPerClient,
		arrivals:          maxClientArrivals,
		arrivalsPerIP:     min(perIP*arrivalsPerClient, maxClientArrivals),
		pendingBytes:      maxClientPendingBytes,
		pendingBytesPerIP: maxClientPendingBytesPerIP,
		rateBurst:         float64(perIP * requestBurstPerClient),
		ratePerSecond:     float64(perIP * requestRatePerClient),
	}
}

// handleClientConn serves an ephemeral, untrusted client connection.
// The connection is never added to the peer mesh, never reconnected, and is
// closed when idle. Each request stream passes the per-IP gates before any
// handler work. The Retry round-trip (VerifySourceAddress on the transport)
// has already validated the source address by the time this runs.
func (n *Node) handleClientConn(conn *quic.Conn) {
	ip := clientIP(conn.RemoteAddr())

	if err := n.clientGate.admitConn(ip); err != nil {
		conn.CloseWithError(refusedCode, err.Error())
		return
	}
	defer n.clientGate.releaseConn(ip)

	logger.Debug("client connection accepted", "ip", ip)
	go refuseGossip(conn)

	for {
		ctx, cancel := context.WithTimeout(n.ctx, clientIdleTimeout)
		stream, err := conn.AcceptStream(ctx)
		cancel()

		if err != nil {
			conn.CloseWithError(0, "idle")
			return
		}

		if err := n.clientGate.admitArrival(ip); err != nil {
			conn.CloseWithError(refusedCode, err.Error())
			return
		}

		go n.serveClientStream(ip, stream)
	}
}

// refuseGossip closes the connection of a client that opens a unidirectional stream. Only
// peers gossip, and nothing would ever read those streams.
func refuseGossip(conn *quic.Conn) {
	if _, err := conn.AcceptUniStream(conn.Context()); err == nil {
		conn.CloseWithError(refusedCode, "a client does not gossip")
	}
}

// serveClientStream passes a request through the per-IP gates, reads it, dispatches it
// through the request handler, and writes the response. A request is refused as soon as
// a gate says so, whatever is left to read of it.
func (n *Node) serveClientStream(ip string, stream *quic.Stream) {
	defer releaseStream(stream)

	stream.SetReadDeadline(time.Now().Add(clientIdleTimeout))

	data, release, err := n.clientGate.readRequest(stream, ip)
	n.clientGate.endArrival(ip)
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
