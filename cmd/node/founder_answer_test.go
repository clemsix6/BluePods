package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/binary"
	"io"
	"math/big"
	"sync/atomic"
	"testing"
	"time"

	"github.com/quic-go/quic-go"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
)

// servingAnswer returns, byte for byte, what a running node that holds the given vertices
// answers a founder asking about itself.
func servingAnswer(t *testing.T, asker ed25519.PrivateKey, vertices ...heldVertex) []byte {
	t.Helper()

	n := newFetchTestNode(t)
	entries := make([]consensus.VertexEntry, len(vertices))
	for i, v := range vertices {
		entries[i] = consensus.VertexEntry{Round: v.round, Data: v.data}
	}
	n.dag = consensus.New(n.storage, consensus.NewValidatorSet(nil), nil, n.systemPod, 0, n.cfg.PrivateKey, n.state,
		consensus.WithListenerMode(), consensus.WithDeferredStart(), consensus.WithImportData(entries, nil))
	t.Cleanup(func() { n.dag.Close() })

	data, err := n.handleClientMessage(network.EncodeGetLastVertex(&network.GetLastVertexRequest{Producer: deriveOwner(asker)}))
	if err != nil {
		t.Fatalf("answer: %v", err)
	}

	return data
}

// TestLastVertexServed has a running node answer the question, from each history it may
// hold.
func TestLastVertexServed(t *testing.T) {
	own, other := testNodeKey(t), testNodeKey(t)
	mine := signedAt(t, own, 70, 0)

	for name, tc := range map[string]struct {
		vertices []heldVertex                  // vertices are what the node holds
		want     network.GetLastVertexResponse // want is what it answers
	}{
		"nothing":              {nil, network.GetLastVertexResponse{}},
		"another producer":     {history(t, other, 5, 1), network.GetLastVertexResponse{Held: true}},
		"a history cut below":  {[]heldVertex{signedAt(t, other, 4, 0), signedAt(t, other, 3, 0)}, network.GetLastVertexResponse{Held: true, LowestRound: 3}},
		"several of the asker": {append(history(t, other, 100, 1), signedAt(t, own, 0, 0), mine, signedAt(t, own, 69, 0)), network.GetLastVertexResponse{Held: true, Vertex: mine.data}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := network.DecodeGetLastVertexResp(servingAnswer(t, own, tc.vertices...))
			if err != nil {
				t.Fatalf("read the answer: %v", err)
			}
			if got.Held != tc.want.Held || got.LowestRound != tc.want.LowestRound || !bytes.Equal(got.Vertex, tc.want.Vertex) {
				t.Errorf("answered %+v, want %+v", got, tc.want)
			}
		})
	}
}

// TestLastVertexNotServedWithoutEngine asks a node that has not built its engine. It gives
// no answer, which nobody can take for holding nothing.
func TestLastVertexNotServedWithoutEngine(t *testing.T) {
	data, err := newFetchTestNode(t).handleClientMessage(network.EncodeGetLastVertex(&network.GetLastVertexRequest{}))
	if err == nil {
		t.Errorf("answered %x", data)
	}
}

// TestACutAnswerIsNoAnswer cuts what a running node answers, when it shows a vertex of the
// asker and when it shows none, at every length short of the whole.
func TestACutAnswerIsNoAnswer(t *testing.T) {
	own, other := testNodeKey(t), testNodeKey(t)

	for name, whole := range map[string][]byte{
		"shows a vertex": servingAnswer(t, own, signedAt(t, other, 0, 0), signedAt(t, own, 3, 0)),
		"shows none":     servingAnswer(t, own, signedAt(t, other, 0, 0)),
		"holds nothing":  servingAnswer(t, own),
	} {
		if _, err := network.DecodeGetLastVertexResp(whole); err != nil {
			t.Fatalf("%s: the whole answer is refused: %v", name, err)
		}
		for size := range whole {
			if _, err := network.DecodeGetLastVertexResp(whole[:size]); err == nil {
				t.Errorf("%s: accepted the first %d bytes of %d", name, size, len(whole))
			}
		}
	}
}

// framed returns a message as it travels: its length, then its bytes.
func framed(message []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(message))), message...)
}

// rawPeer accepts connections as the owner of key, below the network layer, so that it can
// break its rules. It hands every request stream to reply once the request is read, and
// counts in heard what the node sends without being asked.
func rawPeer(t *testing.T, key ed25519.PrivateKey, reply func(conn *quic.Conn, stream *quic.Stream)) (addr string, heard *atomic.Int32) {
	t.Helper()

	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatalf("certificate: %v", err)
	}
	listener, err := quic.ListenAddr("127.0.0.1:0", &tls.Config{
		Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}},
		NextProtos:   []string{registrationALPN},
	}, nil)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	heard = new(atomic.Int32)
	go func() {
		for {
			conn, err := listener.Accept(context.Background())
			if err != nil {
				return
			}
			go countGossip(conn, heard)
			go answerRaw(conn, reply)
		}
	}()

	return listener.Addr().String(), heard
}

// countGossip counts the one-way messages that arrive on a connection.
func countGossip(conn *quic.Conn, heard *atomic.Int32) {
	for {
		if _, err := conn.AcceptUniStream(context.Background()); err != nil {
			return
		}
		heard.Add(1)
	}
}

// answerRaw reads each request of a connection and hands its stream to reply.
func answerRaw(conn *quic.Conn, reply func(conn *quic.Conn, stream *quic.Stream)) {
	for {
		stream, err := conn.AcceptStream(context.Background())
		if err != nil {
			return
		}
		io.ReadFull(stream, make([]byte, len(framed(network.EncodeGetLastVertex(&network.GetLastVertexRequest{})))))
		reply(conn, stream)
	}
}

// TestABrokenAnswerIsNoAbsence starts a founder whose only peer was reached and breaks its
// answer. The founder does not start, writes nothing, sends nothing, and says why.
func TestABrokenAnswerIsNoAbsence(t *testing.T) {
	own, other := testNodeKey(t), testNodeKey(t)
	shows := servingAnswer(t, own, signedAt(t, other, 0, 0), signedAt(t, own, 3, 0))
	none := servingAnswer(t, own, signedAt(t, other, 0, 0))

	// sends writes these bytes, then ends the stream as a peer that has said everything.
	sends := func(data []byte) func(*quic.Conn, *quic.Stream) {
		return func(_ *quic.Conn, stream *quic.Stream) { stream.Write(data); stream.Close() }
	}

	const malformed = "malformed get-last-vertex response"
	const unknown = "not a get-last-vertex response"
	for name, tc := range map[string]struct {
		reply func(*quic.Conn, *quic.Stream) // reply is what the peer does with the request
		why   string                         // why is the reason the founder gives
	}{
		"a vertex cut by one byte":      {sends(framed(shows[:len(shows)-1])), malformed},
		"a vertex cut in the middle":    {sends(framed(shows[:len(shows)/2])), malformed},
		"a vertex cut away":             {sends(framed(shows[:len(none)])), malformed},
		"an absence cut by one byte":    {sends(framed(none[:len(none)-1])), unknown},
		"an absence cut to its tag":     {sends(framed(none[:1])), unknown},
		"an empty message":              {sends(framed(nil)), unknown},
		"a stream closed at once":       {sends(nil), "read response"},
		"a stream closed in the length": {sends(framed(shows)[:2]), "read response"},
		"a stream closed after it":      {sends(framed(none)[:4]), "read response"},
		"a stream closed halfway":       {sends(framed(shows)[:len(shows)/2]), "read response"},
		"an absence closed halfway":     {sends(framed(none)[:len(none)/2]), "read response"},
		"a stream reset halfway": {func(_ *quic.Conn, stream *quic.Stream) {
			stream.Write(framed(shows)[:len(shows)/2])
			stream.CancelWrite(1)
		}, "read response"},
		"a connection closed halfway": {func(conn *quic.Conn, stream *quic.Stream) {
			stream.Write(framed(none)[:len(none)/2])
			conn.CloseWithError(0, "")
		}, "no usable answer"},
		"an older message":    {sends(framed(network.EncodeGetVertexRangeResp(&network.GetVertexRangeResponse{}))), unknown},
		"an older absence":    {sends(framed(network.EncodeGetVertexResp(&network.GetVertexResponse{}))), unknown},
		"an unknown message":  {sends(framed(append([]byte{0xEE}, none[1:]...))), unknown},
		"the question itself": {sends(framed(network.EncodeGetLastVertex(&network.GetLastVertexRequest{}))), unknown},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			key := testNodeKey(t)
			addr, heard := rawPeer(t, key, tc.reply)
			met := founderAt(t, key, addr)
			n := firstStart(t, own, met)

			err := n.runFound()
			requireRefusal(t, n, err, met, "no usable answer")
			requireRefusal(t, n, err, met, tc.why)
			if count := heard.Load(); count != 0 {
				t.Errorf("the founder sent %d messages", count)
			}
		})
	}
}

// TestAWholeAnswerOverTheSamePeer checks that the peer of the broken answers is understood
// when it breaks nothing, so that what refuses the others is what they break.
func TestAWholeAnswerOverTheSamePeer(t *testing.T) {
	own, key := testNodeKey(t), testNodeKey(t)
	none := servingAnswer(t, own, signedAt(t, key, 0, 0))
	addr, _ := rawPeer(t, key, func(_ *quic.Conn, stream *quic.Stream) { stream.Write(framed(none)); stream.Close() })

	if err := firstStart(t, own, founderAt(t, key, addr)).askOtherFounders(testLimits); err != nil {
		t.Errorf("refused: %v", err)
	}
}

// TestHowOftenAFounderIsAsked counts the requests a founder receives: one when its answer
// can be used, whatever it holds, and no more than the tries when none ever can. The
// question then ends.
func TestHowOftenAFounderIsAsked(t *testing.T) {
	other := testNodeKey(t)
	for name, tc := range map[string]struct {
		respond answer // respond is what the founder answers
		want    int32  // want is how many requests it receives
	}{
		"a usable answer":    {holding(history(t, other, 600, 4)...), 1},
		"no usable one ever": {func([]byte) ([]byte, error) { return nil, nil }, int32(testLimits.tries)},
	} {
		t.Run(name, func(t *testing.T) {
			var asked atomic.Int32
			key := testNodeKey(t)
			peer := startPeer(t, key, func(request []byte) ([]byte, error) {
				asked.Add(1)
				return tc.respond(request)
			})

			err := firstStart(t, testNodeKey(t), founderAt(t, key, peer.Addr())).askOtherFounders(testLimits)
			if (err == nil) != (tc.want == 1) {
				t.Errorf("ended with %v", err)
			}
			if got := asked.Load(); got != tc.want {
				t.Errorf("asked %d times, want %d", got, tc.want)
			}
		})
	}
}
