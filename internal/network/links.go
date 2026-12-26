//go:build !js

package network

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/quic-go/quic-go"
)

// A node may hold several connections with one peer: both sides dialed at the same time,
// or the peer came back before its previous connection was seen dead. All of them carry
// what they receive, and the last one established is the one used for sending, since it
// is the one most recently known to work. The peer is gone when none is left.
//
// Nothing here picks one of two crossed connections and closes the other: a side cannot
// tell a second connection from the return of a peer whose first one is dead, and would
// then close the one that works.

const (
	// replacedCode is the QUIC application error code that ends a connection because the
	// peer opened another one.
	replacedCode quic.ApplicationErrorCode = 3

	// replacementTimeout bounds how long a node told that its connection was replaced waits
	// for the one that replaces it. It only has to take note of a connection it has already
	// opened, so the bound is reached only when it gave that one up, or was lied to.
	replacementTimeout = time.Second
)

// addLink records a new connection with a peer. It reports whether the peer is new, which
// is when no other connection linked it to this node, and how many peers are connected.
// It ends the previous connection the same peer opened, if any, so that dialing again and
// again costs this node one connection. The side that dialed ends nothing: were both to
// choose, each could end the connection the other keeps.
func (n *Node) addLink(keyHex string, p *Peer) (found bool, peerCount int) {
	n.peersMu.Lock()
	links := n.peers[keyHex]
	found = len(links) == 0

	var replaced *Peer
	if i := slices.IndexFunc(links, func(l *Peer) bool { return !l.dialed }); i >= 0 && !p.dialed {
		replaced = links[i]
		links = slices.Delete(links, i, i+1)
	}

	n.peers[keyHex] = append(links, p)
	peerCount = len(n.peers)
	n.peersMu.Unlock()

	if replaced != nil {
		replaced.closed.Store(true)
		replaced.conn.CloseWithError(replacedCode, "replaced")
	}

	return found, peerCount
}

// removeReplacedLink forgets a connection that the peer ended because it saw this node open
// another one, and reports whether it did. The peer learns of the other one first, and may
// end this one before the other is recorded here: it would then look like the loss of a peer
// that never left, so this waits until another connection is there. It gives up when none
// comes, or when the connection ended for any other reason.
func (n *Node) removeReplacedLink(keyHex string, p *Peer) bool {
	// Streams end a little before the connection says why.
	<-p.conn.Context().Done()

	var ended *quic.ApplicationError
	if !errors.As(context.Cause(p.conn.Context()), &ended) || ended.ErrorCode != replacedCode {
		return false
	}

	const pause = 5 * time.Millisecond

	for deadline := time.Now().Add(replacementTimeout); time.Now().Before(deadline); time.Sleep(pause) {
		if n.removeSpareLink(keyHex, p) {
			return true
		}
	}

	return false
}

// removeSpareLink forgets a connection that ended, unless it is the last one with its peer.
// It reports whether the connection is forgotten.
func (n *Node) removeSpareLink(keyHex string, p *Peer) bool {
	n.peersMu.Lock()
	defer n.peersMu.Unlock()

	links := n.peers[keyHex]
	i := slices.Index(links, p)
	if i < 0 {
		return true
	}

	if len(links) == 1 {
		return false
	}
	n.peers[keyHex] = slices.Delete(links, i, i+1)

	return true
}

// removeLink forgets a connection that ended. It reports whether the peer is gone, which
// is when no other connection links it to this node, and how many peers stay connected.
func (n *Node) removeLink(keyHex string, p *Peer) (gone bool, peerCount int) {
	n.peersMu.Lock()
	defer n.peersMu.Unlock()

	links := n.peers[keyHex]
	i := slices.Index(links, p)
	if i < 0 {
		return false, len(n.peers)
	}

	links = slices.Delete(links, i, i+1)
	if len(links) > 0 {
		n.peers[keyHex] = links
		return false, len(n.peers)
	}

	delete(n.peers, keyHex)

	return true, len(n.peers)
}

// currentLink returns the connection used for sending among those with one peer, nil when
// there is none.
func currentLink(links []*Peer) *Peer {
	if len(links) == 0 {
		return nil
	}

	return links[len(links)-1]
}
