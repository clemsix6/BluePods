package network

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// silence opens count streams on a connection and leaves each without a word.
func silence(t *testing.T, conn *quic.Conn, kind string, count int) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	for range count {
		var err error
		if kind == "gossip" {
			var stream *quic.SendStream
			if stream, err = conn.OpenUniStreamSync(ctx); err == nil {
				stream.Write([]byte{0})
			}
		} else {
			var stream *quic.Stream
			if stream, err = conn.OpenStreamSync(ctx); err == nil {
				stream.Write([]byte{0})
			}
		}

		if err != nil {
			return // turned away, which is one of the outcomes under test
		}
	}
}

// TestSilentStreams_CloseTheConnection checks streams that say nothing are counted: past
// what an IP may have, its connection is closed. A validator is not.
func TestSilentStreams_CloseTheConnection(t *testing.T) {
	const allowed = 8

	for _, kind := range []string{"gossip", "request"} {
		for _, rank := range []string{"guest", "validator", "client"} {
			if kind == "gossip" && rank == "client" {
				continue // a client may not gossip at all
			}

			t.Run(rank+" "+kind, func(t *testing.T) {
				guests, clients := guestLimits, testClientLimits
				guests.arrivalsPerIP, clients.arrivalsPerIP = allowed, allowed

				host := startTestNode(t)
				host.guestGate, host.clientGate = newClientGate(guests), newClientGate(clients)
				list := knowValidators(host)

				var conn *quic.Conn
				if rank == "client" {
					conn = connectClient(t, host)
				} else {
					n, peer := join(t, host)
					conn = peer.conn
					if rank == "validator" {
						list.add(n)
					}
				}

				silence(t, conn, kind, allowed)
				time.Sleep(settleTime)
				if conn.Context().Err() != nil {
					t.Fatalf("turned away with the %d streams it may open", allowed)
				}

				silence(t, conn, kind, 1)
				time.Sleep(settleTime)
				if closed := conn.Context().Err() != nil; closed != (rank != "validator") {
					t.Fatalf("closed for one stream too many: %v", closed)
				}
			})
		}
	}
}

// TestGossip_StreamsMustEnd checks a message is handled without waiting for the end of its
// stream, and that a guest leaving the stream open is turned away. A validator is not.
func TestGossip_StreamsMustEnd(t *testing.T) {
	for rank, turnedAway := range map[string]bool{"guest": true, "validator": false} {
		t.Run(rank, func(t *testing.T) {
			host := startTestNode(t)
			host.messageTimeout = time.Second
			list := knowValidators(host)

			var heard atomic.Int64
			host.OnMessage(func(*Peer, []byte) { heard.Add(1) })

			n, peer := join(t, host)
			if rank == "validator" {
				list.add(n)
			}

			stream, err := peer.conn.OpenUniStream()
			if err != nil {
				t.Fatalf("open: %v", err)
			}
			stream.Write(announce(2, []byte("ok")))
			waitFor(t, "the message is handled", func() bool { return heard.Load() == 1 })
			if ended(peer) {
				t.Fatal("turned away before the end was due")
			}

			time.Sleep(host.messageTimeout + settleTime)
			if ended(peer) != turnedAway {
				t.Fatalf("turned away: %v, want %v", ended(peer), turnedAway)
			}
			if got := openIn(host.guestGate); got != 0 {
				t.Fatalf("%d still counted", got)
			}
		})
	}
}

// TestClient_MayNotGossip checks the connection of a client that opens a stream nothing
// reads is closed.
func TestClient_MayNotGossip(t *testing.T) {
	_, conn := serveClient(t, func(data []byte) []byte { return data })

	stream, err := conn.OpenUniStream()
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	stream.Write([]byte{0})

	waitFor(t, "the client is turned away", func() bool { return conn.Context().Err() != nil })
}

// TestRequests_ServedAtOnceAreCapped checks how many requests a node serves at once for the
// guests of one IP, and that validators have no such cap.
func TestRequests_ServedAtOnceAreCapped(t *testing.T) {
	const peers, askedByEach = 2, maxGuestStreamsPerIP * 3 / 4

	for rank, want := range map[string]int64{"guest": maxGuestStreamsPerIP, "validator": peers * askedByEach} {
		t.Run(rank, func(t *testing.T) {
			host := startTestNode(t)
			list := knowValidators(host)

			var serving atomic.Int64
			finish := make(chan struct{})
			defer close(finish)
			host.OnRequest(func(*Peer, []byte) ([]byte, error) {
				serving.Add(1)
				<-finish
				return nil, nil
			})

			for range peers {
				n, peer := join(t, host)
				if rank == "validator" {
					list.add(n)
				}
				for range askedByEach {
					openClientStream(t, peer.conn).Write(announce(2, []byte("hi")))
				}
			}

			waitFor(t, "requests are served", func() bool { return serving.Load() >= want })
			time.Sleep(settleTime)
			if got := serving.Load(); got != want {
				t.Fatalf("%d requests served at once, want %d", got, want)
			}
		})
	}
}

// TestAnnouncements_WeighNothing checks messages announced and never sent take nothing from
// the memory guests share.
func TestAnnouncements_WeighNothing(t *testing.T) {
	const messages = 100

	host := startTestNode(t)
	knowValidators(host)
	_, peer := join(t, host)

	for range messages {
		sendUnfinished(t, peer, "gossip", 0)
	}
	waitFor(t, "every message is counted as arriving", func() bool { return openIn(host.guestGate) >= messages })

	if got := heldBytes(host); got != 0 {
		t.Fatalf("%d bytes counted for messages that sent none", got)
	}
}

// TestResponse_NobodyReadsIsGivenUp checks a node stops writing a response its peer does not
// read.
func TestResponse_NobodyReadsIsGivenUp(t *testing.T) {
	host := startTestNode(t)
	host.responseTimeout = time.Second
	host.OnRequest(func(*Peer, []byte) ([]byte, error) { return make([]byte, maxMessageSize), nil })
	knowValidators(host)

	_, peer := join(t, host)
	openClientStream(t, peer.conn).Write(announce(2, []byte("hi")))

	waitFor(t, "the request is being served", func() bool { return openIn(host.guestGate) > 0 })
	time.Sleep(host.responseTimeout / 2)
	if openIn(host.guestGate) == 0 {
		t.Fatal("given up before its time")
	}
	waitFor(t, "the response is given up", func() bool { return openIn(host.guestGate) == 0 })
}
