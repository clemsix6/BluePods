package network

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/quic-go/quic-go"
)

// TestLocalAddr_StaysOnTheLoopback checks a node on this machine is reached from the
// loopback address, on a port no other program can hold there, and any other node from
// whatever address leads to it.
func TestLocalAddr_StaysOnTheLoopback(t *testing.T) {
	for remote, want := range map[string]string{
		"127.0.0.1:9000":     "127.0.0.1",
		"[::1]:9000":         "::1",
		"192.0.2.7:9000":     "",
		"[2001:db8::7]:9000": "",
	} {
		addr, err := net.ResolveUDPAddr("udp", remote)
		if err != nil {
			t.Fatalf("resolve %s: %v", remote, err)
		}

		got := localAddr(addr)
		if host := got.IP; (want == "") != (host == nil) || (want != "" && host.String() != want) {
			t.Errorf("%s is reached from %v, want %q", remote, got, want)
		}

		socket, err := net.ListenUDP("udp", got)
		if err != nil {
			t.Errorf("no socket to reach %s: %v", remote, err)
			continue
		}
		socket.Close()
	}
}

// TestDial_ReachesALocalNodeFromTheLoopback checks a connection to a node on this machine
// leaves from the loopback address, and gives its port back once closed.
func TestDial_ReachesALocalNodeFromTheLoopback(t *testing.T) {
	n := startTestNode(t)

	conn, err := Dial(context.Background(), n.Addr(), &tls.Config{InsecureSkipVerify: true, NextProtos: []string{alpnProtocol}}, nil)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}

	from := conn.LocalAddr().(*net.UDPAddr)
	if !from.IP.IsLoopback() {
		t.Errorf("the connection leaves from %v", from)
	}

	conn.CloseWithError(0, "")
	waitFor(t, "the port is free again", func() bool {
		socket, err := net.ListenUDP("udp", from)
		if err != nil {
			return false
		}
		socket.Close()

		return true
	})
}

// startScriptedServer accepts connections as a node does, and hands their first stream to
// serve in place of a node's own handling. It returns its address.
func startScriptedServer(t *testing.T, serve func(stream *quic.Stream)) string {
	t.Helper()

	cert, err := generateCertificate(generateTestKey(t))
	if err != nil {
		t.Fatalf("generate certificate: %v", err)
	}

	config := &tls.Config{Certificates: []tls.Certificate{cert}, NextProtos: []string{alpnProtocol}}

	listener, err := quic.ListenAddr("127.0.0.1:0", config, nil)
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { listener.Close() })

	go func() {
		conn, err := listener.Accept(t.Context())
		if err != nil {
			return
		}

		if stream, err := conn.AcceptStream(t.Context()); err == nil {
			serve(stream)
		}
	}()

	return listener.Addr().String()
}

// TestAsk_BringsBackTheAnswer checks the request reaches the node whole, and its answer the
// caller.
func TestAsk_BringsBackTheAnswer(t *testing.T) {
	addr := startScriptedServer(t, func(stream *quic.Stream) {
		if request, err := readMessage(stream); err == nil {
			writeMessage(stream, append([]byte("answer to "), request...))
		}
	})

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	answer, err := Ask(ctx, addr, []byte("a question"))
	if err != nil {
		t.Fatalf("ask: %v", err)
	}

	if string(answer) != "answer to a question" {
		t.Errorf("answer = %q", answer)
	}
}

// TestAsk_EndsAtItsDeadline checks a node that accepts and never answers holds its caller
// no longer than the caller's own deadline, or than the moment it gives up.
func TestAsk_EndsAtItsDeadline(t *testing.T) {
	const patience = 500 * time.Millisecond

	for name, limit := range map[string]func() (context.Context, context.CancelFunc){
		"deadline": func() (context.Context, context.CancelFunc) {
			return context.WithTimeout(context.Background(), patience)
		},
		"cancelled": func() (context.Context, context.CancelFunc) {
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(patience, cancel)

			return ctx, cancel
		},
	} {
		t.Run(name, func(t *testing.T) {
			reached := make(chan struct{})
			addr := startScriptedServer(t, func(*quic.Stream) { close(reached) })

			ctx, cancel := limit()
			defer cancel()

			start := time.Now()
			_, err := Ask(ctx, addr, []byte("a question"))

			if took := time.Since(start); took > patience+time.Second {
				t.Errorf("gave up after %s", took)
			}

			if !errors.Is(err, ctx.Err()) || ctx.Err() == nil {
				t.Errorf("error = %v, want the end of the context", err)
			}

			select {
			case <-reached:
			default:
				t.Error("the server never got the request, so this proves nothing")
			}
		})
	}
}

// TestAsk_RefusesAnAnswerTooLarge checks an announced length above the limit ends the
// exchange at once, without waiting for the bytes.
func TestAsk_RefusesAnAnswerTooLarge(t *testing.T) {
	addr := startScriptedServer(t, func(stream *quic.Stream) {
		stream.Write(announce(maxMessageSize+1, nil))
	})

	ctx, cancel := context.WithTimeout(context.Background(), framingTestTimeout)
	defer cancel()

	_, err := Ask(ctx, addr, []byte("a question"))
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("error = %v, want a refusal of the length", err)
	}

	if ctx.Err() != nil {
		t.Error("the bytes were waited for")
	}
}
