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

// TestClientStream_OverBudgetIsRefusedFromItsPrefix checks the bytes a client's
// pending requests announce count against its budget before any of them is read: once
// they fill it, a further request is refused at once, and served again when they end.
func TestClientStream_OverBudgetIsRefusedFromItsPrefix(t *testing.T) {
	conn := dialAsClient(t, func(data []byte) []byte { return data })

	holder := openClientStream(t, conn)
	if _, err := holder.Write(announce(maxClientPendingBytesPerIP-1, nil)); err != nil {
		t.Fatalf("write prefix: %v", err)
	}
	time.Sleep(100 * time.Millisecond)

	refused := openClientStream(t, conn)
	refused.Write(announce(2, nil))
	if _, err := io.ReadAll(refused); err != nil {
		t.Fatalf("over-budget request was left waiting for its body: %v", err)
	}

	holder.CancelWrite(streamAbortCode)
	time.Sleep(100 * time.Millisecond)

	served := openClientStream(t, conn)
	served.Write(announce(2, []byte("ok")))
	if got, err := readMessage(served); err != nil || string(got) != "ok" {
		t.Fatalf("request after the budget was freed: %q, %v", got, err)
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

// dialAsClient starts a node answering requests with handler and returns a connection
// to it without a certificate, as an anonymous client opens one.
func dialAsClient(t *testing.T, handler func([]byte) []byte) *quic.Conn {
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

	conn, err := quic.DialAddr(ctx, n.Addr(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{alpnProtocol}}, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	t.Cleanup(func() { conn.CloseWithError(0, "") })

	return conn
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
