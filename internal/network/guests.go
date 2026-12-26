package network

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"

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

	// maxGuestPendingBytesPerIP caps the memory the messages of the guests of one IP may
	// hold. It takes several messages of the largest size.
	maxGuestPendingBytesPerIP = 4 * maxMessageSize

	// maxGuestPendingBytes caps the memory the messages of all guests may hold.
	maxGuestPendingBytes = 1 << 30

	// maxGuestPendingSends caps the messages waiting for one guest. It is far below what a
	// validator is given: each holds a goroutine, and all guests may stop reading at once.
	maxGuestPendingSends = 64

	// guestRateBurst is how many requests the guests of one IP may send at once.
	guestRateBurst = 512

	// guestRatePerSecond is how many requests per second they may keep sending: well above
	// a client, since a node that joins asks for the vertices it misses.
	guestRatePerSecond = 256

	// maxGuestRedials is how many times in a row a lost peer that is not a validator is
	// dialed before it is forgotten.
	maxGuestRedials = 10
)

// guestLimits is what the guests are allowed.
var guestLimits = gateLimits{
	streamsPerIP:      maxGuestStreamsPerIP,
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

// admitPeer makes a peer of an incoming connection. Only a guest can be refused: a
// validator finds its place however many guests are there.
func (n *Node) admitPeer(conn *quic.Conn, pubKey ed25519.PublicKey) (*Peer, error) {
	n.admitMu.Lock()
	defer n.admitMu.Unlock()

	if !n.isValidator(pubKey) {
		if err := n.checkGuestRoom(clientIP(conn.RemoteAddr()), pubKey); err != nil {
			return nil, err
		}
	}

	return n.setupPeer(conn, conn.RemoteAddr().String(), false)
}

// checkGuestRoom reports whether one more guest may come from an IP. The guests are
// counted among the peers when it matters rather than kept in a counter: one that becomes a
// validator gives its place back without having to reconnect.
func (n *Node) checkGuestRoom(ip string, pubKey ed25519.PublicKey) error {
	_, guests := n.rankedPeers()

	var others []string
	for _, g := range guests {
		// A new connection takes the place of the previous one with the same peer.
		if !bytes.Equal(g.publicKey, pubKey) {
			others = append(others, clientIP(g.conn.RemoteAddr()))
		}
	}

	return guestRoom(others, ip)
}

// guestRoom reports whether a guest may come from ip when others, given by IP, are there.
func guestRoom(others []string, ip string) error {
	if len(others) >= maxGuests {
		return &ResourceLimitError{Resource: "guests"}
	}

	sameIP := 0
	for _, other := range others {
		if other == ip {
			sameIP++
		}
	}

	if sameIP >= maxGuestsPerIP {
		return &ResourceLimitError{Resource: "guests-per-ip"}
	}

	return nil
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

// rememberAddr keeps the address a peer is dialed at when it is lost.
func (n *Node) rememberAddr(keyHex, addr string) {
	n.knownAddrsMu.Lock()
	n.knownAddrs[keyHex] = addr
	n.knownAddrsMu.Unlock()
}

// forgetAddr drops the address of a peer that is no longer dialed.
func (n *Node) forgetAddr(keyHex string) {
	n.knownAddrsMu.Lock()
	delete(n.knownAddrs, keyHex)
	n.knownAddrsMu.Unlock()
}

// isWorthDialing reports whether a lost peer is one to look for: a validator, or a peer
// this node had dialed itself. Looking for every guest would leave one task running for
// each identity that ever came by.
func (n *Node) isWorthDialing(p *Peer) bool {
	keyHex := hex.EncodeToString(p.publicKey)

	n.knownAddrsMu.RLock()
	_, known := n.knownAddrs[keyHex]
	n.knownAddrsMu.RUnlock()

	// A guest may have become a validator since it connected.
	if !known && n.isValidator(p.publicKey) {
		n.rememberAddr(keyHex, p.address)
		return true
	}

	return known
}
