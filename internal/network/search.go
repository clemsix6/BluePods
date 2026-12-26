package network

import (
	"crypto/ed25519"
	"encoding/hex"
	"time"
)

// maxGuestRedials is how many times a lost peer that is not a validator is dialed before it
// is forgotten.
const maxGuestRedials = 10

// knownAddr is where a peer is dialed when it is lost.
type knownAddr struct {
	addr      string // addr is the address of the peer
	tries     int    // tries counts the dials since the peer last stayed connected
	searching bool   // searching is whether a task is looking for the peer
}

// rememberAddr keeps the address a peer is dialed at when it is lost.
func (n *Node) rememberAddr(keyHex, addr string) {
	n.knownAddrsMu.Lock()
	defer n.knownAddrsMu.Unlock()

	if known := n.knownAddrs[keyHex]; known != nil {
		known.addr = addr
		return
	}

	n.knownAddrs[keyHex] = &knownAddr{addr: addr}
}

// beginSearch reports whether to start looking for a lost peer, which reconnectPeer then
// does. The peer is a validator, or one this node had dialed itself: looking for every
// guest would leave a task running for each identity that ever came by. A single task
// looks for each peer, however often it comes and goes.
func (n *Node) beginSearch(p *Peer) bool {
	keyHex := hex.EncodeToString(p.publicKey)
	validator := n.isValidator(p.publicKey)

	n.knownAddrsMu.Lock()
	defer n.knownAddrsMu.Unlock()

	known := n.knownAddrs[keyHex]
	if known == nil {
		if !validator {
			return false
		}

		// A guest may have become a validator since it connected.
		known = &knownAddr{addr: p.address}
		n.knownAddrs[keyHex] = known
	}

	// A peer that turns this node away lets it finish its handshake first, so connecting
	// is not enough to start counting again.
	if time.Since(p.since) >= maxReconnectDelay {
		known.tries = 0
	}

	if known.searching {
		return false
	}
	known.searching = true

	return true
}

// reconnectPeer dials a lost peer with exponential backoff until it stays connected. A
// validator is looked for until it returns, any other peer a limited number of times.
func (n *Node) reconnectPeer(pubKey ed25519.PublicKey) {
	for delay := n.reconnectDelay; ; delay = min(2*delay, maxReconnectDelay) {
		select {
		case <-n.ctx.Done():
			return
		case <-time.After(delay):
		}

		addr, ok := n.nextDial(pubKey)
		if !ok {
			return
		}

		if peer, err := n.Connect(addr); err == nil {
			n.callOnConnect(peer)
		}
	}
}

// nextDial returns the address to dial a lost peer at. ok is false when its search is over:
// the peer is connected, or was dialed enough.
func (n *Node) nextDial(pubKey ed25519.PublicKey) (addr string, ok bool) {
	keyHex := hex.EncodeToString(pubKey)
	validator := n.isValidator(pubKey)

	n.knownAddrsMu.Lock()
	defer n.knownAddrsMu.Unlock()

	known := n.knownAddrs[keyHex]
	if known == nil {
		return "", false
	}

	// Read under the lock beginSearch takes: a peer lost right after this finds that
	// nobody looks for it any more.
	if n.GetPeer(pubKey) != nil {
		known.searching = false
		return "", false
	}

	if known.tries >= maxGuestRedials && !validator {
		delete(n.knownAddrs, keyHex)
		return "", false
	}
	known.tries++

	return known.addr, true
}
