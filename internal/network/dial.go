package network

import (
	"context"
	"crypto/tls"
	"fmt"
	"net"

	"github.com/quic-go/quic-go"
)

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
