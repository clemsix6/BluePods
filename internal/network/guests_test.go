package network

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// validatorList is a set of validators a test changes while its nodes run.
type validatorList struct {
	mu   sync.Mutex      // mu protects keys
	keys map[string]bool // keys holds the public keys of the validators
}

// knowValidators gives node a validator list, empty at first.
func knowValidators(node *Node) *validatorList {
	l := &validatorList{keys: make(map[string]bool)}
	node.SetValidatorPredicate(func(key ed25519.PublicKey) bool {
		l.mu.Lock()
		defer l.mu.Unlock()

		return l.keys[string(key)]
	})

	return l
}

// add makes a validator of a node.
func (l *validatorList) add(node *Node) {
	l.mu.Lock()
	l.keys[string(node.PublicKey())] = true
	l.mu.Unlock()
}

// join connects a new node to host and waits until host holds it as a peer.
func join(t *testing.T, host *Node) (*Node, *Peer) {
	t.Helper()

	n := startTestNode(t)
	peer, err := n.Connect(host.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	waitFor(t, "the host holds its new peer", func() bool { return host.GetPeer(n.PublicKey()) != nil })

	return n, peer
}

// TestGossip_GuestsTakeNoValidatorPlace checks every validator receives every message
// however many guests are connected, and that only a few guests receive each.
func TestGossip_GuestsTakeNoValidatorPlace(t *testing.T) {
	const fanout, validators, guests, messages = 3 * maxGuestsPerMessage, 3, 4 * maxGuestsPerMessage, 50

	source := startTestNode(t)
	list := knowValidators(source)

	var toValidators, toGuests atomic.Int64
	for i := range validators + guests {
		n, _ := join(t, source)
		received := &toGuests
		if i < validators {
			list.add(n)
			received = &toValidators
		}
		n.OnMessage(func(*Peer, []byte) { received.Add(1) })
	}

	for i := range messages {
		source.Gossip([]byte{1, byte(i)}, fanout)
	}

	waitFor(t, "every validator has every message", func() bool { return toValidators.Load() == validators*messages })
	waitFor(t, "guests have their own share", func() bool { return toGuests.Load() == maxGuestsPerMessage*messages })
	time.Sleep(settleTime)
	if got := toGuests.Load(); got != maxGuestsPerMessage*messages {
		t.Fatalf("guests received %d messages, want %d of each", got, maxGuestsPerMessage)
	}
}

// TestPeers_ValidatorsComeFirst checks whoever goes through the peers in order asks the
// validators before the guests.
func TestPeers_ValidatorsComeFirst(t *testing.T) {
	host := startTestNode(t)
	list := knowValidators(host)

	for i := range 12 {
		n, _ := join(t, host)
		if i%3 == 0 {
			list.add(n)
		}
	}

	var ranks []bool
	for _, p := range host.Peers() {
		ranks = append(ranks, host.isValidator(p.PublicKey()))
	}

	if want := append(slices.Repeat([]bool{true}, 4), slices.Repeat([]bool{false}, 8)...); !slices.Equal(ranks, want) {
		t.Fatalf("validators at %v, want the first four", ranks)
	}
}

// TestGuests_AreRefusedPastTheirPlacesValidatorsNever fills the places of one IP: one more
// guest is refused, a validator enters, and a guest that becomes a validator gives its
// place back.
func TestGuests_AreRefusedPastTheirPlacesValidatorsNever(t *testing.T) {
	host := startTestNode(t)
	list := knowValidators(host)

	first, _ := join(t, host)
	for range maxGuestsPerIP - 1 {
		join(t, host)
	}

	refused := startTestNode(t)
	peer, err := refused.Connect(host.Addr())
	if err == nil {
		waitFor(t, "the guest in excess is turned away", func() bool { return peer.conn.Context().Err() != nil })
	}
	if host.GetPeer(refused.PublicKey()) != nil {
		t.Fatal("the guest in excess is a peer")
	}

	validator := startTestNode(t)
	list.add(validator)
	if _, err := validator.Connect(host.Addr()); err != nil {
		t.Fatalf("a validator is refused: %v", err)
	}
	waitFor(t, "the validator is a peer", func() bool { return host.GetPeer(validator.PublicKey()) != nil })

	list.add(first)
	join(t, host)
}

// places returns count places held by guests from each IP.
func places(count int, dialed bool, ips ...string) (held []guestPlace) {
	for _, ip := range ips {
		held = append(held, slices.Repeat([]guestPlace{{ip: ip, dialed: dialed}}, count)...)
	}

	return held
}

// TestPlaceFor_TheHeaviestIPGivesWay checks who gives its place to a new guest once every
// place is held.
func TestPlaceFor_TheHeaviestIPGivesWay(t *testing.T) {
	var few, many []string
	for i := range maxGuests {
		many = append(many, fmt.Sprint(i))
	}
	few = many[:maxGuests/maxGuestsPerIP]

	dialedLast := append(places(1, true, many[1:]...), guestPlace{ip: "alone"})

	for name, tc := range map[string]struct {
		held   []guestPlace // held are the places held
		from   string       // from is the IP of the new guest
		taken  string       // taken is the IP that gives a place, empty when none does
		refuse string       // refuse names the cap that refuses the new guest, empty when it enters
	}{
		"a place is free":                    {held: places(1, false, many[1:]...), from: "new"},
		"a few IPs hold every place":         {held: places(maxGuestsPerIP, false, few...), from: "new", taken: "any"},
		"every guest has its own IP":         {held: places(1, false, many...), from: "new", taken: "any"},
		"one that came by itself goes first": {held: dialedLast, from: "new", taken: "alone"},
		"dialed guests give way too":         {held: places(1, true, many...), from: "new", taken: "any"},
		"the IP holds as much as any":        {held: places(1, false, many...), from: many[0], refuse: "guests"},
		"the IP holds all it may":            {held: places(maxGuestsPerIP, false, "full"), from: "full", refuse: "guests-per-ip"},
		"one IP more than the others": {
			held: append(places(1, false, many[2:]...), places(2, false, "heavy")...), from: "new", taken: "heavy",
		},
	} {
		t.Run(name, func(t *testing.T) {
			taken, err := placeFor(tc.from, tc.held, maxGuests)

			var limit *ResourceLimitError
			if tc.refuse != "" {
				if !errors.As(err, &limit) || limit.Resource != tc.refuse {
					t.Fatalf("refused by %v, want %q", err, tc.refuse)
				}
				return
			}
			if err != nil {
				t.Fatalf("refused: %v", err)
			}

			switch {
			case (taken < 0) != (tc.taken == ""):
				t.Fatalf("place taken: %d, want one: %v", taken, tc.taken != "")
			case taken >= 0 && tc.taken != "any" && tc.held[taken].ip != tc.taken:
				t.Fatalf("the place is taken from %s, want %s", tc.held[taken].ip, tc.taken)
			}
		})
	}
}

// TestUnfinishedMessages_HoldLittleAndNotForLong checks what a peer never finishes sending
// is bounded, whoever it is and whatever the kind of message, then given up.
func TestUnfinishedMessages_HoldLittleAndNotForLong(t *testing.T) {
	const messages, sent = 100, 1 << 20

	for _, rank := range []string{"guest", "validator"} {
		for _, kind := range []string{"request", "gossip"} {
			t.Run(rank+" "+kind, func(t *testing.T) {
				host := startTestNode(t)
				host.messageTimeout = 3 * time.Second
				list := knowValidators(host)

				n, peer := join(t, host)
				if rank == "validator" {
					list.add(n)
				}
				hostPeer := host.GetPeer(n.PublicKey())
				held := func() int { return heldBytes(host) + int(hostPeer.held.Load()) }

				var most atomic.Int64
				for range messages {
					sendUnfinished(t, peer, kind, sent)
					most.Store(max(most.Load(), int64(held())))
				}

				if got := most.Load(); got == 0 || got > maxGuestPendingBytesPerIP {
					t.Fatalf("%d bytes held at most, want some and no more than %d", got, maxGuestPendingBytesPerIP)
				}
				waitFor(t, "nothing is held any more", func() bool { return held() == 0 })
			})
		}
	}
}

// heldBytes returns the memory counted against the guests of a node.
func heldBytes(n *Node) int {
	n.guestGate.mu.Lock()
	defer n.guestGate.mu.Unlock()

	return n.guestGate.pendingBytes
}

// sendUnfinished sends the start of a message larger than what follows. A write the other
// side gave up reading fails, and a guest is disconnected when it leaves gossip unfinished:
// both are among the outcomes under test.
func sendUnfinished(t *testing.T, peer *Peer, kind string, size int) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	start := announce(maxMessageSize, make([]byte, size))
	if kind == "gossip" {
		stream, err := peer.conn.OpenUniStreamSync(ctx)
		if peer.conn.Context().Err() != nil {
			return
		}
		if err != nil {
			t.Fatalf("open stream: %v", err)
		}
		stream.SetWriteDeadline(time.Now().Add(framingTestTimeout))
		stream.Write(start)
		return
	}

	stream, err := peer.conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	stream.SetWriteDeadline(time.Now().Add(framingTestTimeout))
	stream.Write(start)
}

// TestRequests_OnlyGuestsAreCounted checks a guest asking without pause is slowed down
// and a validator is not.
func TestRequests_OnlyGuestsAreCounted(t *testing.T) {
	const requests = 2 * guestRateBurst

	host := startTestNode(t)
	host.OnRequest(func(_ *Peer, data []byte) ([]byte, error) { return data, nil })
	list := knowValidators(host)

	served := func(peer *Peer) (count int) {
		host.guestGate.mu.Lock()
		clear(host.guestGate.scopes)
		host.guestGate.mu.Unlock()

		for range requests {
			ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
			if _, err := peer.Request(ctx, []byte("hi")); err == nil {
				count++
			}
			cancel()
		}

		return count
	}

	n, peer := join(t, host)
	if got := served(peer); got < guestRateBurst || got == requests {
		t.Fatalf("a guest got %d answers out of %d, want its burst and not all", got, requests)
	}

	list.add(n)
	if got := served(peer); got != requests {
		t.Fatalf("a validator got %d answers out of %d", got, requests)
	}
}

// TestLostPeer_IsDialedOnlyWhenItMatters checks a node looks for a validator it lost, even
// one that came as a guest, and leaves a guest alone.
func TestLostPeer_IsDialedOnlyWhenItMatters(t *testing.T) {
	for name, becomesValidator := range map[string]bool{"guest": false, "validator": true} {
		t.Run(name, func(t *testing.T) {
			host, lost := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: 20 * time.Millisecond})
			if err := host.Start(); err != nil {
				t.Fatalf("start: %v", err)
			}
			list := knowValidators(host)

			n, peer := join(t, host)
			if becomesValidator {
				list.add(n)
			}

			// The side that ends a connection does not dial again: a new one comes from
			// the host.
			peer.Close()
			waitFor(t, "the peer is lost", func() bool { return lost.Load() == 1 })
			time.Sleep(settleTime)

			if got := host.ConnectedPeers() == 1; got != becomesValidator {
				t.Fatalf("dialed again: %v, want %v", got, becomesValidator)
			}
		})
	}
}

// TestLostPeer_IsForgottenAfterAWhile checks a node stops looking for a peer it had dialed
// when that peer never returns, unless it is a validator.
func TestLostPeer_IsForgottenAfterAWhile(t *testing.T) {
	host, _ := newWatchedNode(t, Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0", ReconnectDelay: time.Microsecond})
	list := knowValidators(host)

	guest, validator := startTestNode(t), startTestNode(t)
	list.add(validator)

	known := func(n *Node) bool {
		host.knownAddrsMu.Lock()
		defer host.knownAddrsMu.Unlock()

		return host.knownAddrs[hex.EncodeToString(n.PublicKey())] != nil
	}

	for _, n := range []*Node{guest, validator} {
		// An address that cannot be resolved fails at once, unlike a silent one.
		host.rememberAddr(hex.EncodeToString(n.PublicKey()), "nowhere")
		host.wg.Go(func() { host.reconnectPeer(n.PublicKey()) })
	}

	waitFor(t, "the guest is forgotten", func() bool { return !known(guest) })
	time.Sleep(settleTime)
	if !known(validator) {
		t.Fatal("a validator is forgotten")
	}
}

// TestGuest_EntersTheMesh checks a certificate is enough to be a peer: a node must hear
// the gossip before the network knows it as a validator.
func TestGuest_EntersTheMesh(t *testing.T) {
	host := startTestNode(t)
	knowValidators(host)

	var heard atomic.Int64
	host.OnMessage(func(*Peer, []byte) { heard.Add(1) })

	n, peer := join(t, host)
	n.OnMessage(func(*Peer, []byte) { heard.Add(1) })

	if err := peer.Send([]byte("from the guest")); err != nil {
		t.Fatalf("send: %v", err)
	}
	host.Broadcast([]byte("to the guest"))

	waitFor(t, "each hears the other", func() bool { return heard.Load() == 2 })
}
