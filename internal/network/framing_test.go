package network

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"runtime"
	"testing"
	"testing/iotest"
	"time"

	"github.com/quic-go/quic-go"
)

// framingTestTimeout is far above a local round-trip.
const framingTestTimeout = 3 * time.Second

// allocatedBy returns how many bytes f allocated.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)

	return after.TotalAlloc - before.TotalAlloc
}

// announce returns a length prefix followed by body, which may be shorter.
func announce(length int, body []byte) []byte {
	return append(binary.BigEndian.AppendUint32(nil, uint32(length)), body...)
}

// TestReadMessage_RoundTrip checks every message up to the size limit comes back
// whole, however the network cuts it, and with no spare capacity behind it.
func TestReadMessage_RoundTrip(t *testing.T) {
	sizes := []int{0, 1, firstReadSize - 1, firstReadSize, firstReadSize + 1, 3*firstReadSize + 7, 1 << 20, maxMessageSize}

	for _, size := range sizes {
		body := make([]byte, size)
		for i := range body {
			body[i] = byte(i * 7)
		}

		var framed bytes.Buffer
		if err := writeMessage(&framed, body); err != nil {
			t.Fatalf("write %d bytes: %v", size, err)
		}

		got, err := readMessage(iotest.HalfReader(&framed))
		if err != nil {
			t.Fatalf("read %d bytes: %v", size, err)
		}

		if !bytes.Equal(got, body) {
			t.Fatalf("message of %d bytes came back altered", size)
		}

		if cap(got) != len(got) {
			t.Fatalf("message of %d bytes has %d bytes of spare capacity", size, cap(got)-len(got))
		}
	}
}

// TestReadMessage_AnnouncedLengthReservesNothing checks a sender that announces the
// largest message and sends almost none of it costs almost no memory.
func TestReadMessage_AnnouncedLengthReservesNothing(t *testing.T) {
	const budget = 256 << 10

	for _, sent := range []int{0, 1, firstReadSize} {
		frame := announce(maxMessageSize, make([]byte, sent))

		spent := allocatedBy(func() {
			if _, err := readMessage(bytes.NewReader(frame)); err == nil {
				t.Error("truncated message accepted")
			}
		})

		if spent > budget {
			t.Fatalf("%d bytes sent made the reader allocate %d bytes", sent, spent)
		}
	}
}

// TestReadMessage_RefusesOversize checks a message above the limit is refused from
// its prefix.
func TestReadMessage_RefusesOversize(t *testing.T) {
	if _, err := readMessage(bytes.NewReader(announce(maxMessageSize+1, nil))); err == nil {
		t.Fatal("oversize message accepted")
	}
}

// TestDecodeGetValidatorsResp_CountIsNotBelieved checks a count of validators the
// message does not carry is refused without reserving room for them.
func TestDecodeGetValidatorsResp_CountIsNotBelieved(t *testing.T) {
	const budget = 256 << 10

	data := binary.BigEndian.AppendUint32(append([]byte{MsgTagGetValidatorsResp}, make([]byte, 8)...), 1<<22)

	spent := allocatedBy(func() {
		if _, err := DecodeGetValidatorsResp(data); err == nil {
			t.Error("truncated validator list accepted")
		}
	})

	if spent > budget {
		t.Fatalf("%d bytes made the decoder allocate %d bytes", len(data), spent)
	}
}

// fillBudget opens a request that holds the whole byte budget of the test's IP: the
// buffer doubles as bytes arrive, so just over half of them are enough.
func fillBudget(t *testing.T, conn *quic.Conn) *quic.Stream {
	t.Helper()

	holder := openClientStream(t, conn)
	if _, err := holder.Write(announce(maxClientPendingBytesPerIP, make([]byte, maxClientPendingBytesPerIP/2+1))); err != nil {
		t.Fatalf("fill the budget: %v", err)
	}
	time.Sleep(200 * time.Millisecond)

	return holder
}

// payDebt makes whole again the allowance of every IP, for a test that moves many bytes to
// check something else.
func payDebt(n *Node) {
	n.clientGate.mu.Lock()
	defer n.clientGate.mu.Unlock()

	for _, s := range n.clientGate.scopes {
		s.tokens = clientRateBurst
	}
}

// TestClientStream_AnnouncedBytesBlockNobody checks a request that announces the whole
// byte budget of its IP and sends nothing leaves the other clients of that IP served.
func TestClientStream_AnnouncedBytesBlockNobody(t *testing.T) {
	conn := dialAsClient(t, func(data []byte) []byte { return data })

	if _, err := openClientStream(t, conn).Write(announce(maxClientPendingBytesPerIP, nil)); err != nil {
		t.Fatalf("announce: %v", err)
	}
	time.Sleep(100 * time.Millisecond)

	const size = 1 << 20
	served := openClientStream(t, conn)
	served.Write(announce(size, make([]byte, size)))
	if got, err := readMessage(served); err != nil || len(got) != size {
		t.Fatalf("request of %d bytes: %d bytes, %v", size, len(got), err)
	}
}

// TestClientStream_OverBudget checks a request is refused once the bytes its IP already
// holds fill the budget. The sender learns it at once, even in the middle of a large
// body, the refusals use up none of the connection's streams, and requests are served
// again when the holder ends.
func TestClientStream_OverBudget(t *testing.T) {
	n, conn := serveClient(t, func(data []byte) []byte { return data })
	holder := fillBudget(t, conn)
	payDebt(n)

	const size = 4 << 20
	start := time.Now()
	large := openClientStream(t, conn)
	large.Write(announce(size, make([]byte, size)))
	if got, err := readMessage(large); err == nil {
		t.Fatalf("over-budget request answered with %d bytes", len(got))
	}
	if waited := time.Since(start); waited > framingTestTimeout/2 {
		t.Fatalf("the sender learned of the refusal after %v", waited)
	}

	for range clientRateBurst / 2 {
		refused := openClientStream(t, conn)
		refused.Write(announce(2, nil))
		if _, err := io.ReadAll(refused); err != nil {
			t.Fatalf("over-budget request was left waiting for its body: %v", err)
		}
	}

	holder.CancelWrite(streamAbortCode)
	time.Sleep(100 * time.Millisecond)

	served := openClientStream(t, conn)
	served.Write(announce(2, []byte("ok")))
	if got, err := readMessage(served); err != nil || string(got) != "ok" {
		t.Fatalf("request after the budget was freed: %q, %v", got, err)
	}
}

// TestClientStream_LongMessagesUseUpTheRate checks a client pays for the bytes of its
// request and for those of the answer: a long one goes through whole, and the request
// that follows is refused.
func TestClientStream_LongMessagesUseUpTheRate(t *testing.T) {
	const long = (clientRateBurst + clientRatePerSecond) * clientBytesPerToken

	for name, tc := range map[string]struct{ request, answer int }{
		"long request": {long, 1},
		"long answer":  {1, long},
	} {
		t.Run(name, func(t *testing.T) {
			conn := dialAsClient(t, func([]byte) []byte { return make([]byte, tc.answer) })

			first := openClientStream(t, conn)
			first.Write(announce(tc.request, make([]byte, tc.request)))
			if got, err := readMessage(first); err != nil || len(got) != tc.answer {
				t.Fatalf("got %d bytes of %d, %v", len(got), tc.answer, err)
			}

			next := openClientStream(t, conn)
			next.Write(announce(1, []byte{0}))
			if _, err := readMessage(next); err == nil {
				t.Fatal("the next request was served")
			}
		})
	}
}

// TestClientStream_RefusalsKeepTheConnectionUsable checks refused requests give their
// streams back: more of them than a connection may have open at once leave it usable.
func TestClientStream_RefusalsKeepTheConnectionUsable(t *testing.T) {
	conn := dialAsClient(t, func(data []byte) []byte { return data })

	for i := range 2 * maxIncomingBidiStreams {
		stream := openClientStream(t, conn)
		stream.Write(announce(maxMessageSize+1, []byte("never read")))
		if _, err := io.ReadAll(stream); err != nil {
			t.Fatalf("refusal %d: %v", i, err)
		}
	}
}

// TestClientConn_CutUploadLeavesNothing checks a client that disconnects in the middle
// of an upload leaves nothing counted against its IP.
func TestClientConn_CutUploadLeavesNothing(t *testing.T) {
	n, conn := serveClient(t, func(data []byte) []byte { return data })

	held := func() (total int) {
		n.clientGate.mu.Lock()
		defer n.clientGate.mu.Unlock()

		for _, s := range n.clientGate.scopes {
			total += s.conns + s.streams + s.pendingBytes
		}

		return total
	}

	if _, err := openClientStream(t, conn).Write(announce(100, []byte("half"))); err != nil {
		t.Fatalf("write: %v", err)
	}
	time.Sleep(100 * time.Millisecond)
	if held() == 0 {
		t.Fatal("the upload never reached the gate")
	}

	conn.CloseWithError(0, "")
	for deadline := time.Now().Add(framingTestTimeout); held() != 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("something is still counted against an IP nothing is open from")
		}
	}
}

// TestClientStream_RefusesOversize checks a request above the message-size limit ends
// without an answer and leaves the connection usable.
func TestClientStream_RefusesOversize(t *testing.T) {
	conn := dialAsClient(t, func(data []byte) []byte { return data })

	oversize := openClientStream(t, conn)
	oversize.Write(announce(maxMessageSize+1, nil))
	if _, err := readMessage(oversize); err == nil || errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("oversize request: err = %v, want a closed stream", err)
	}

	served := openClientStream(t, conn)
	served.Write(announce(2, []byte("ok")))
	if got, err := readMessage(served); err != nil || string(got) != "ok" {
		t.Fatalf("request after an oversize one: %q, %v", got, err)
	}
}

// dialAsClient is serveClient for a test that only needs the connection.
func dialAsClient(t *testing.T, handler func([]byte) []byte) *quic.Conn {
	t.Helper()

	_, conn := serveClient(t, handler)

	return conn
}

// serveClient starts a node answering requests with handler and returns it with a
// connection to it without a certificate, as an anonymous client opens one.
func serveClient(t *testing.T, handler func([]byte) []byte) (*Node, *quic.Conn) {
	t.Helper()

	n, err := NewNode(Config{PrivateKey: generateTestKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	n.OnRequest(func(_ *Peer, data []byte) ([]byte, error) { return handler(data), nil })
	if err := n.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}
	t.Cleanup(func() { n.Close() })

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	conn, err := Dial(ctx, n.Addr(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{alpnProtocol}}, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })

	return n, conn
}

// openClientStream opens a request stream bounded by the test timeout.
func openClientStream(t *testing.T, conn *quic.Conn) *quic.Stream {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	stream.SetDeadline(time.Now().Add(framingTestTimeout))

	return stream
}
