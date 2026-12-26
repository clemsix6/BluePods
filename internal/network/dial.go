//go:build !js

package network

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"
	"time"

	"github.com/quic-go/quic-go"
)

const (
	// AskTimeout is how long to give Ask when nothing else bounds the exchange.
	AskTimeout = 8 * time.Second

	// askDialTimeout bounds the connection alone, so that a node that is down is given up on
	// before the whole time is spent.
	askDialTimeout = 5 * time.Second

	// askIdleTimeout ends a connection the node has stopped answering on.
	askIdleTimeout = 30 * time.Second

	// askKeepAlive is how often a connection that waits for its answer shows it is alive.
	askKeepAlive = 10 * time.Second
)

// Ask opens a connection to the node at addr, sends one request and returns its answer.
// ctx bounds the whole exchange, and the dial has a shorter bound of its own.
//
// It does not check who answers: the caller believes an answer for its signatures, or takes
// it as the word of whoever holds the address.
func Ask(ctx context.Context, addr string, request []byte) ([]byte, error) {
	dialCtx, cancel := context.WithTimeout(ctx, askDialTimeout)
	defer cancel()

	conn, err := Dial(dialCtx, addr,
		&tls.Config{InsecureSkipVerify: true, NextProtos: []string{alpnProtocol}},
		&quic.Config{MaxIdleTimeout: askIdleTimeout, KeepAlivePeriod: askKeepAlive})
	if err != nil {
		return nil, fmt.Errorf("dial %s:\n%w", addr, err)
	}
	defer conn.CloseWithError(0, "")

	// Closing the connection is what ends a read under way when ctx does.
	defer context.AfterFunc(ctx, func() { conn.CloseWithError(0, "") })()

	answer, err := askOn(ctx, conn, request)
	if ctx.Err() != nil && err != nil {
		return nil, fmt.Errorf("no answer from %s:\n%w", addr, ctx.Err())
	}

	return answer, err
}

// askOn sends one request on a stream of its own and reads the answer.
func askOn(ctx context.Context, conn *quic.Conn, request []byte) ([]byte, error) {
	stream, err := conn.OpenStreamSync(ctx)
	if err != nil {
		return nil, fmt.Errorf("open stream:\n%w", err)
	}
	defer stream.Close()

	if err := writeMessage(stream, request); err != nil {
		return nil, fmt.Errorf("write request:\n%w", err)
	}

	answer, err := readMessage(stream)
	if err != nil {
		return nil, fmt.Errorf("read answer:\n%w", err)
	}

	return answer, nil
}

// Dial connects to a node from a socket of its own, closed with the connection. It is for
// whoever is not a node of the mesh: a node dials from the socket it listens on.
func Dial(ctx context.Context, addr string, tlsConfig *tls.Config, config *quic.Config) (*quic.Conn, error) {
	remote, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, fmt.Errorf("resolve address:\n%w", err)
	}

	socket, err := net.ListenUDP("udp", localAddr(remote))
	if err != nil {
		return nil, fmt.Errorf("open socket:\n%w", err)
	}

	conn, err := quic.Dial(ctx, socket, remote, tlsConfig, config)
	if err != nil {
		socket.Close()
		return nil, err
	}

	context.AfterFunc(conn.Context(), func() { socket.Close() })

	return conn, nil
}

// localAddr returns the address to open a socket on to reach remote: the loopback address
// for a node on this machine, any address otherwise. macOS may give a socket opened on
// any address a port that another program already holds on the loopback address, and
// that program then receives the node's answers.
func localAddr(remote *net.UDPAddr) *net.UDPAddr {
	if remote.IP.IsLoopback() {
		return &net.UDPAddr{IP: remote.IP}
	}

	return &net.UDPAddr{}
}
