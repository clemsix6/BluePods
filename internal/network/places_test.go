package network

import (
	"crypto/ed25519"
	"encoding/hex"
	"net"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// manyIPs is the socket of a node that sees its local peers as if each came from its own IP.
type manyIPs struct {
	net.PacketConn
	mu   sync.RWMutex   // mu protects ipOf
	ipOf map[int]net.IP // ipOf gives the IP to show for a source port
}

// ReadFrom reads a packet and shows it as coming from the IP of its sender.
func (m *manyIPs) ReadFrom(b []byte) (int, net.Addr, error) {
	n, addr, err := m.PacketConn.ReadFrom(b)
	if from, ok := addr.(*net.UDPAddr); ok {
		m.mu.RLock()
		defer m.mu.RUnlock()

		if ip := m.ipOf[from.Port]; ip != nil {
			return n, &net.UDPAddr{IP: ip, Port: from.Port}, err
		}
	}

	return n, addr, err
}

// WriteTo sends a packet to the local peer behind the IP it was shown with.
func (m *manyIPs) WriteTo(b []byte, addr net.Addr) (int, error) {
	return m.PacketConn.WriteTo(b, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: addr.(*net.UDPAddr).Port})
}

// startManyIPsNode starts a node with room for few guests, and returns it with a function
// that starts a peer behind the given IP and connects it.
func startManyIPsNode(t *testing.T, guests int) (host *Node, joinFrom func(ip string) *Peer) {
	t.Helper()

	host, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	host.maxGuests = guests

	socket := &manyIPs{PacketConn: host.transport.Conn, ipOf: make(map[int]net.IP)}
	host.transport = &quic.Transport{Conn: socket, VerifySourceAddress: host.transport.VerifySourceAddress}
	if err := host.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}
	t.Cleanup(func() { host.Close() })

	return host, func(ip string) *Peer {
		t.Helper()

		n, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: time.Hour})
		if err != nil {
			t.Fatalf("create peer: %v", err)
		}
		if err := n.Start(); err != nil {
			t.Fatalf("start peer: %v", err)
		}
		t.Cleanup(func() { n.Close() })

		socket.mu.Lock()
		socket.ipOf[n.transport.Conn.LocalAddr().(*net.UDPAddr).Port] = net.ParseIP(ip)
		socket.mu.Unlock()

		peer, err := n.Connect(host.Addr())
		if err != nil {
			t.Fatalf("connect: %v", err)
		}

		return peer
	}
}

// ended reports whether a connection is closed.
func ended(p *Peer) bool { return p.conn.Context().Err() != nil }

// TestGuests_OneIPCannotCloseTheDoor fills every place from one IP: a guest from another one
// still enters, in the place of one of them, and the first IP cannot take it back.
func TestGuests_OneIPCannotCloseTheDoor(t *testing.T) {
	const room = 4

	host, joinFrom := startManyIPsNode(t, room)
	knowValidators(host)

	var greedy []*Peer
	for range room {
		greedy = append(greedy, joinFrom("203.0.113.1"))
	}
	waitFor(t, "every place is held", func() bool { return host.ConnectedPeers() == room })

	newcomer := joinFrom("198.51.100.7")
	waitFor(t, "the newcomer is a peer", func() bool { return host.GetPeer(newcomer.node.PublicKey()) != nil })

	gone := func() (count int) {
		for _, p := range greedy {
			if ended(p) {
				count++
			}
		}

		return count
	}
	waitFor(t, "one guest gave its place", func() bool { return gone() == 1 })

	again := joinFrom("203.0.113.1")
	waitFor(t, "the first IP is refused one more", func() bool { return ended(again) })
	time.Sleep(settleTime)
	if ended(newcomer) || host.ConnectedPeers() != room || gone() != 1 {
		t.Fatalf("newcomer gone: %v, %d peers, %d places given, want the newcomer, %d and 1", ended(newcomer), host.ConnectedPeers(), gone(), room)
	}
}

// TestGuests_DialedOnesAreCounted checks a node does not go past the places of an IP by
// dialing: registering a validator is enough to be dialed.
func TestGuests_DialedOnesAreCounted(t *testing.T) {
	host := startTestNode(t)
	knowValidators(host)

	for range maxGuestsPerIP {
		if _, err := host.Connect(startTestNode(t).Addr()); err != nil {
			t.Fatalf("connect: %v", err)
		}
	}

	if _, err := host.Connect(startTestNode(t).Addr()); err == nil {
		t.Fatal("one more peer of the same IP was let in because this node dialed it")
	}
	if got := host.ConnectedPeers(); got != maxGuestsPerIP {
		t.Fatalf("%d peers, want %d", got, maxGuestsPerIP)
	}
}

// TestGuests_EnteringTogetherAreAllCounted has many guests come at once for a single place.
func TestGuests_EnteringTogetherAreAllCounted(t *testing.T) {
	const together = 20

	host := startTestNode(t)
	host.maxGuests = 1

	// Telling who is a validator takes long enough for every arrival to look at the
	// peers before any other is recorded, were nothing to prevent it.
	validator := startTestNode(t)
	host.SetValidatorPredicate(func(key ed25519.PublicKey) bool {
		time.Sleep(5 * time.Millisecond)
		return string(key) == string(validator.PublicKey())
	})
	if _, err := validator.Connect(host.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}
	waitFor(t, "the validator is a peer", func() bool { return host.ConnectedPeers() == 1 })

	var arrivals sync.WaitGroup
	for range together {
		n := startTestNode(t)
		arrivals.Go(func() { n.Connect(host.Addr()) })
	}
	arrivals.Wait()

	for deadline := time.Now().Add(2 * settleTime); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if got := host.ConnectedPeers(); got > 2 {
			t.Fatalf("%d guests entered for a single place", got-1)
		}
	}
}

// TestGuest_ThatReturnsKeepsItsPlace checks a guest that connects again before its first
// connection is seen dead is not counted twice.
func TestGuest_ThatReturnsKeepsItsPlace(t *testing.T) {
	host := startTestNode(t)
	host.maxGuests = 1
	knowValidators(host)

	n, first := join(t, host)
	second, err := n.Connect(host.Addr())
	if err != nil {
		t.Fatalf("connect again: %v", err)
	}
	waitFor(t, "the first connection is replaced", func() bool { return ended(first) })
	time.Sleep(settleTime)

	if ended(second) || host.GetPeer(n.PublicKey()) == nil {
		t.Fatal("the guest is refused because of its own previous connection")
	}
}

// TestDropPeer_FreesItsPlaceAtOnce checks nothing is left of a dropped peer, whatever the
// number of its connections, as soon as the call returns.
func TestDropPeer_FreesItsPlaceAtOnce(t *testing.T) {
	host := startTestNode(t)
	knowValidators(host)

	n, toHost := join(t, host)
	toGuest, err := host.Connect(n.Addr())
	if err != nil {
		t.Fatalf("connect back: %v", err)
	}

	host.dropPeer(host.GetPeer(n.PublicKey()))
	if host.ConnectedPeers() != 0 {
		t.Fatal("the peer still holds its place")
	}
	waitFor(t, "both connections end", func() bool { return ended(toHost) && ended(toGuest) })
}

// TestRefusedGuest_GivesUp checks a node turned away right after its handshake stops dialing,
// as it does when nobody answers.
func TestRefusedGuest_GivesUp(t *testing.T) {
	host := startTestNode(t)
	host.maxGuests = 1
	knowValidators(host)
	join(t, host)

	refused, turnedAway := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: time.Microsecond})
	knowValidators(refused)
	refused.Connect(host.Addr())

	waitFor(t, "the node stops looking for its host", func() bool {
		refused.knownAddrsMu.Lock()
		defer refused.knownAddrsMu.Unlock()

		return len(refused.knownAddrs) == 0
	})
	time.Sleep(settleTime)

	if got := turnedAway.Load(); got > maxGuestRedials+1 {
		t.Fatalf("dialed %d times, want no more than %d after the first", got, maxGuestRedials)
	}
}

// TestLostPeer_IsLookedForOnce checks a peer that comes and goes is looked for by a single
// task, found again by it, and looked for again when it is lost later.
func TestLostPeer_IsLookedForOnce(t *testing.T) {
	const cycles = 5

	host, lost := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: time.Second})
	if err := host.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	list := knowValidators(host)

	n := startTestNode(t)
	list.add(n)

	var dialed atomic.Int64
	n.OnConnect(func(*Peer) { dialed.Add(1) })

	for i := range cycles {
		peer, err := n.Connect(host.Addr())
		if err != nil {
			t.Fatalf("connect: %v", err)
		}
		waitFor(t, "the peer is there", func() bool { return host.GetPeer(n.PublicKey()) != nil })
		seen := host.GetPeer(n.PublicKey())
		peer.Close()
		waitFor(t, "the peer is lost", func() bool { return lost.Load() == int64(i+1) })

		if host.beginSearch(seen) {
			t.Fatal("a second task would look for the same peer")
		}
	}

	waitFor(t, "the peer is found again", func() bool { return dialed.Load() > 0 })
	time.Sleep(settleTime)
	if got := dialed.Load(); got != 1 {
		t.Fatalf("dialed %d times for one lost peer", got)
	}

	waitFor(t, "the search is over", func() bool {
		host.knownAddrsMu.Lock()
		defer host.knownAddrsMu.Unlock()

		return !host.knownAddrs[hex.EncodeToString(n.PublicKey())].searching
	})
	n.GetPeer(host.PublicKey()).Close()
	waitFor(t, "the peer is found once more", func() bool { return dialed.Load() == 2 })
}
