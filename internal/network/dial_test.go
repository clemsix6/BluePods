package network

import (
	"context"
	"crypto/tls"
	"net"
	"testing"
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
