package network

import (
	"context"
	"crypto/tls"
	"encoding/binary"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// streamTestTimeout is far above a local round-trip, so only a stream that never
// obtains its slot reaches it.
const streamTestTimeout = 3 * time.Second

// TestRequest_FinishedRequestsReturnTheirStream sends more requests, one after the
// other, than a connection may hold open at once. None overlaps the next, so none may
// be refused a stream, whether the peer answered or its handler failed.
func TestRequest_FinishedRequestsReturnTheirStream(t *testing.T) {
	cases := []struct {
		name    string
		handler func(*Peer, []byte) ([]byte, error) // handler is the serving side
		answers bool                                // answers reports whether the handler replies
	}{
		{name: "answered", answers: true, handler: func(_ *Peer, data []byte) ([]byte, error) { return data, nil }},
		{name: "handler error", handler: func(*Peer, []byte) ([]byte, error) { return nil, context.Canceled }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, b, peerAtoB, _ := newConnectedPair(t)
			b.OnRequest(tc.handler)

			for i := 0; i < maxIncomingBidiStreams+64; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), streamTestTimeout)
				_, err := peerAtoB.Request(ctx, []byte("ping"))
				timedOut := ctx.Err() != nil
				cancel()

				if timedOut || (tc.answers && err != nil) {
					t.Fatalf("request %d found no stream although every earlier one had finished: %v", i, err)
				}
			}
		})
	}
}

// TestClientConn_FinishedRequestsReturnTheirStream checks the same for a client
// without a certificate, whose requests are partly refused by the per-IP gates: a
// refused request gives its stream back like an answered one.
func TestClientConn_FinishedRequestsReturnTheirStream(t *testing.T) {
	n, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	if err := n.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}
	t.Cleanup(func() { n.Close() })
	n.OnRequest(func(_ *Peer, data []byte) ([]byte, error) { return data, nil })

	ctx, cancel := context.WithTimeout(context.Background(), streamTestTimeout)
	defer cancel()

	tlsConfig := &tls.Config{InsecureSkipVerify: true, NextProtos: []string{alpnProtocol}}
	conn, err := quic.DialAddr(ctx, n.Addr(), tlsConfig, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })

	for i := 0; i < maxIncomingBidiStreams+64; i++ {
		ctx, cancel := context.WithTimeout(context.Background(), streamTestTimeout)
		stream, err := conn.OpenStreamSync(ctx)
		cancel()
		if err != nil {
			t.Fatalf("request %d found no stream although every earlier one had finished: %v", i, err)
		}

		stream.SetDeadline(time.Now().Add(streamTestTimeout))
		writeMessage(stream, []byte("ping"))
		readMessage(stream)
		releaseStream(stream)
	}
}

// TestGossip_FinishedStreamsReturnTheirCredit opens more gossip streams, one after
// the other, than a connection may hold open at once. A stream whose end reaches the
// receiver after its message, as a lost packet causes, and a stream announcing a
// message the receiver refuses, must both give their credit back.
func TestGossip_FinishedStreamsReturnTheirCredit(t *testing.T) {
	const payloadSize = 16

	cases := []struct {
		name      string
		announced uint32 // announced is the length the prefix claims
		delivered bool   // delivered reports whether the message reaches the handler
	}{
		{name: "end after the message", announced: payloadSize, delivered: true},
		{name: "message too large", announced: maxMessageSize + 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, b, peerAtoB, _ := newConnectedPair(t)

			var received atomic.Int64
			b.OnMessage(func(*Peer, []byte) { received.Add(1) })

			for i := 0; i < maxSaturatingStreams; i++ {
				ctx, cancel := context.WithTimeout(context.Background(), streamTestTimeout)
				stream, err := peerAtoB.conn.OpenUniStreamSync(ctx)
				cancel()
				if err != nil {
					t.Fatalf("stream %d found no credit although every earlier one had finished: %v", i, err)
				}

				frame := make([]byte, lengthPrefixSize+payloadSize)
				binary.BigEndian.PutUint32(frame, tc.announced)
				binary.BigEndian.PutUint32(frame[lengthPrefixSize:], uint32(i))
				if _, err := stream.Write(frame); err != nil {
					t.Fatalf("write stream %d: %v", i, err)
				}

				deadline := time.Now().Add(streamTestTimeout)
				for tc.delivered && received.Load() <= int64(i) {
					if time.Now().After(deadline) {
						t.Fatalf("message %d never reached the handler", i)
					}
					time.Sleep(20 * time.Microsecond)
				}

				stream.Close()
			}
		})
	}
}

// TestSend_DeliveredMessagesAreNotFailures checks sending reports no failure for a
// message the peer has received, on a connection that carries more of them than it may
// hold open at once: the receiver abandons a stream as soon as it has read the message,
// often before the sender closes it.
func TestSend_DeliveredMessagesAreNotFailures(t *testing.T) {
	_, b, peerAtoB, _ := newConnectedPair(t)

	var received atomic.Int64
	b.OnMessage(func(*Peer, []byte) { received.Add(1) })

	sizes := []int{200, 1500, 40 << 10}
	for i := range maxSaturatingStreams {
		message := make([]byte, sizes[i%len(sizes)])
		binary.BigEndian.PutUint64(message, uint64(i))

		if err := peerAtoB.Send(message); err != nil {
			t.Fatalf("send %d: %v", i, err)
		}
	}

	for deadline := time.Now().Add(streamTestTimeout); received.Load() < maxSaturatingStreams; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d messages received out of %d", received.Load(), maxSaturatingStreams)
		}
	}
}
