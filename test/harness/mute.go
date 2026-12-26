package harness

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"

	"BluePods/internal/network"
)

// AddMutePeers connects count strangers to every alive node. Each joins the mesh like any
// peer, then receives every request and answers none: whoever asks one waits until it gives
// up. They leave with the test.
func (c *Cluster) AddMutePeers(count int) {
	c.t.Helper()

	for range count {
		leave, err := c.addMutePeer()
		if err != nil {
			c.t.Fatalf("add a mute peer: %v", err)
		}
		c.t.Cleanup(leave)
	}
}

// addMutePeer connects one stranger that never answers, and returns what makes it leave.
func (c *Cluster) addMutePeer() (leave func(), err error) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, fmt.Errorf("generate a key:\n%w", err)
	}

	mesh, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		return nil, fmt.Errorf("enter the mesh:\n%w", err)
	}

	done := make(chan struct{})
	mesh.OnRequest(func(*network.Peer, []byte) ([]byte, error) {
		<-done
		return nil, fmt.Errorf("a mute peer never answers")
	})

	if err := mesh.Start(); err != nil {
		return nil, fmt.Errorf("listen:\n%w", err)
	}

	for _, n := range c.Alive() {
		if _, err := mesh.Connect(n.QUICAddr); err != nil {
			return nil, fmt.Errorf("connect to node %d:\n%w", n.Index, err)
		}
	}

	return func() {
		close(done)
		_ = mesh.Close()
	}, nil
}
