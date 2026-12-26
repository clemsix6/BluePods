package harness

import (
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"sync/atomic"

	"BluePods/internal/network"
)

// AddMutePeers connects count strangers to node i. Each joins the mesh like any peer, then
// takes every request and answers none: the node waits on it until it gives up. They leave
// with the test. The returned function counts the requests they took so far: a node picks
// whom it asks, and may never have asked them.
func (c *Cluster) AddMutePeers(i, count int) (asked func() int64) {
	c.t.Helper()

	var taken atomic.Int64

	for range count {
		leave, err := addMutePeer(c.Node(i), &taken)
		if err != nil {
			c.t.Fatalf("add a mute peer to node %d: %v", i, err)
		}
		c.t.Cleanup(leave)
	}

	return taken.Load
}

// addMutePeer connects one stranger that never answers to n, and returns what makes it
// leave. It counts in taken the requests it leaves unanswered.
func addMutePeer(n *Node, taken *atomic.Int64) (leave func(), err error) {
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
		taken.Add(1)
		<-done

		return nil, fmt.Errorf("a mute peer never answers")
	})

	leave = func() {
		close(done)
		_ = mesh.Close()
	}

	if err := mesh.Start(); err != nil {
		leave()
		return nil, fmt.Errorf("listen:\n%w", err)
	}

	if _, err := mesh.Connect(n.QUICAddr); err != nil {
		leave()
		return nil, fmt.Errorf("connect to node %d:\n%w", n.Index, err)
	}

	return leave, nil
}
