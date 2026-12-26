package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"slices"

	"github.com/quic-go/quic-go"
)

// A node lets in whoever presents a certificate: a future validator needs the mesh before
// the network knows it. But a certificate costs nothing, and one machine can make
// thousands. A peer that is not a known validator is therefore a guest: it is served after
// the validators, never in their place, and within limits.

const (
	// maxGuests caps the guests connected to this node.
	maxGuests = 1024

	// maxGuestsPerIP caps those behind one IP. It leaves room for the several nodes a
	// private network or a test runs behind the same address.
	maxGuestsPerIP = 64

	// maxGuestStreamsPerIP caps the requests of the guests of one IP served at once.
	maxGuestStreamsPerIP = 256

	// maxGuestArrivalsPerIP caps the messages of the guests of one IP still arriving. An
	// honest guest has few: each message is short, and takes the time of its journey.
	maxGuestArrivalsPerIP = 2 << 10

	// maxGuestArrivals caps the messages of all guests still arriving. Each holds a
	// goroutine and an open stream, whatever its size.
	maxGuestArrivals = 32 << 10

	// maxGuestPendingBytesPerIP caps what the messages in flight of the guests of one IP
	// may weigh. It takes several messages of the largest size.
	maxGuestPendingBytesPerIP = 4 * maxMessageSize

	// maxGuestPendingBytes caps what the messages in flight of all guests may weigh.
	maxGuestPendingBytes = 1 << 30

	// maxGuestPendingSends caps the messages waiting for one guest. It is far below what a
	// validator is given: each holds a goroutine, and all guests may stop reading at once.
	maxGuestPendingSends = 64

	// maxGuestsPerMessage caps the guests a gossiped message is sent to. They share the
	// line of this node with the validators, for whom the message matters most. A guest
	// receives what this node skips it for from its other peers, or asks for it.
	maxGuestsPerMessage = 8

	// guestRateBurst is how many requests the guests of one IP may send at once.
	guestRateBurst = 512

	// guestRatePerSecond is how many requests per second they may keep sending: well above
	// a client, since a node that joins asks for the vertices it misses.
	guestRatePerSecond = 256
)

// guestLimits is what the guests are allowed.
var guestLimits = gateLimits{
	streamsPerIP:      maxGuestStreamsPerIP,
	arrivals:          maxGuestArrivals,
	arrivalsPerIP:     maxGuestArrivalsPerIP,
	pendingBytes:      maxGuestPendingBytes,
	pendingBytesPerIP: maxGuestPendingBytesPerIP,
	rateBurst:         guestRateBurst,
	ratePerSecond:     guestRatePerSecond,
}

// SetValidatorPredicate sets the test that tells a known validator from a guest. The
// network layer has no validator set of its own. The test may be replaced at any time, and
// is called from several goroutines at once. Until it is set, every peer is a guest.
func (n *Node) SetValidatorPredicate(fn func(ed25519.PublicKey) bool) {
	n.validatorTestMu.Lock()
	n.validatorTest = fn
	n.validatorTestMu.Unlock()
}

// isValidator reports whether a key is the one of a known validator.
func (n *Node) isValidator(pubKey ed25519.PublicKey) bool {
	n.validatorTestMu.RLock()
	fn := n.validatorTest
	n.validatorTestMu.RUnlock()

	return fn != nil && fn(pubKey)
}

// admitPeer makes a peer of a new connection, whichever side dialed. Only a guest can be
// refused: a validator finds its place however many guests are there.
func (n *Node) admitPeer(conn *quic.Conn, pubKey ed25519.PublicKey, addr string, dialed bool) (*Peer, error) {
	n.admitMu.Lock()
	defer n.admitMu.Unlock()

	if !n.isValidator(pubKey) {
		if err := n.makeGuestRoom(clientIP(conn.RemoteAddr()), pubKey); err != nil {
			return nil, err
		}
	}

	return n.setupPeer(conn, pubKey, addr, dialed), nil
}

// makeGuestRoom finds a place for one more guest from an IP, taking it from another guest
// when none is free. The guests are counted among the peers when it matters rather than
// kept in a counter: one that becomes a validator gives its place back without having to
// reconnect. Those this node dialed count too, since registering a validator, which costs
// little, is enough to be dialed.
func (n *Node) makeGuestRoom(ip string, pubKey ed25519.PublicKey) error {
	_, guests := n.rankedPeers()

	// A new connection takes the place of the previous one with the same peer.
	guests = slices.DeleteFunc(guests, func(g *Peer) bool { return bytes.Equal(g.publicKey, pubKey) })

	places := make([]guestPlace, len(guests))
	for i, g := range guests {
		places[i] = guestPlace{ip: clientIP(g.conn.RemoteAddr()), dialed: g.dialed}
	}

	taken, err := placeFor(ip, places, n.maxGuests)
	if err != nil {
		return err
	}

	if taken >= 0 {
		n.dropPeer(guests[taken])
	}

	return nil
}

// guestPlace is a place held by a guest.
type guestPlace struct {
	ip     string // ip is what the guest is counted by
	dialed bool   // dialed is whether this node opened the connection
}

// placeFor returns which of the places held a new guest from ip takes, or -1 when one of the
// total is free. It is one of the IP that holds the most: were a new guest refused instead, a few
// IPs could take every place once and keep this node closed to whoever wants to join.
// Among equals, a guest that came by itself goes before one this node dialed, or others
// could cut this node off from those it chose.
func placeFor(ip string, held []guestPlace, total int) (taken int, err error) {
	perIP := make(map[string]int)
	for _, place := range held {
		perIP[place.ip]++
	}

	if perIP[ip] >= maxGuestsPerIP {
		return 0, &ResourceLimitError{Resource: "guests-per-ip"}
	}

	if len(held) < total {
		return -1, nil
	}

	taken = 0
	for i, place := range held {
		more := perIP[place.ip] - perIP[held[taken].ip]
		if more > 0 || more == 0 && held[taken].dialed && !place.dialed {
			taken = i
		}
	}

	if perIP[held[taken].ip] <= perIP[ip] {
		return 0, &ResourceLimitError{Resource: "guests"}
	}

	return taken, nil
}

// dropPeer closes every connection with a peer and forgets it at once, so that its place is
// free on return.
func (n *Node) dropPeer(p *Peer) {
	n.peersMu.RLock()
	links := slices.Clone(n.peers[hex.EncodeToString(p.publicKey)])
	n.peersMu.RUnlock()

	for _, link := range links {
		// Forgotten before it is closed: the end of the connection is noticed by the
		// goroutine that reads it, which would then do it in its own time.
		link.handleDisconnect()
		link.conn.CloseWithError(refusedCode, "place given to another guest")
	}
}

// rankedPeers returns the connected peers, the validators apart from the guests.
func (n *Node) rankedPeers() (validators, guests []*Peer) {
	n.peersMu.RLock()
	peers := make([]*Peer, 0, len(n.peers))
	for _, links := range n.peers {
		peers = append(peers, currentLink(links))
	}
	n.peersMu.RUnlock()

	for _, p := range peers {
		if n.isValidator(p.publicKey) {
			validators = append(validators, p)
		} else {
			guests = append(guests, p)
		}
	}

	return validators, guests
}
