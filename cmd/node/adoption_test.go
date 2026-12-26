package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
	"BluePods/internal/sync"
)

// testNodeKey returns a random node key.
func testNodeKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return key
}

// serveSnapshots serves the state of a node over QUIC, through the real handlers. Its
// first snapshot is cut a moment after it starts answering, so a joiner that asks right
// away finds none.
func serveSnapshots(t *testing.T, live *Node) *Node {
	t.Helper()

	node, err := network.NewNode(network.Config{PrivateKey: testNodeKey(t), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("network: %v", err)
	}
	t.Cleanup(func() { node.Close() })

	manager := sync.NewSnapshotManager(live.storage, live.dag)
	manager.SetDomainExporter(live.state)
	manager.Start()
	t.Cleanup(manager.Stop)

	n := &Node{cfg: live.cfg, network: node, dag: live.dag, state: live.state, snapManager: manager}
	n.setupRequestHandlers()
	if err := node.Start(); err != nil {
		t.Fatalf("start network: %v", err)
	}

	return n
}

// joinFrom runs the whole sync of a node over dir, which held the state of another
// network in a former life, and returns the node and what the sync ended with.
func joinFrom(t *testing.T, dir string, src syncSource, server *Node, configure func(*Config)) (n *Node, free func(), err error) {
	t.Helper()

	n, free = newFetchTestNodeAt(t, dir, testNodeKey(t))
	_ = n.storage.Set([]byte("m:adoptedNetwork"), make([]byte, 32))
	if _, ok := consensus.AdoptedNetwork(n.storage); !ok {
		t.Fatal("fixture: the directory has no former life")
	}
	n.cfg.Network = src.live.cfg.Network
	n.systemPod = src.live.systemPod
	n.syncBuffer.Store(sync.NewVertexBuffer())
	configure(n.cfg)

	peer, err := n.network.Connect(server.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	err = n.performSync(peer)
	if n.dag == nil {
		t.Fatalf("the sync did not reach the gate: %v", err)
	}
	n.dag.Close()

	return n, free, err
}

// TestOnlyAProvenJoinAdopts joins twice from the same node, each time over a directory
// adopted in a former life. The join the gate refuses leaves no fingerprint, not even the
// former one, so the next start faces the gate again. The other leaves the file's, and a
// node killed right after it resumes with the live set and the round of the snapshot.
func TestOnlyAProvenJoinAdopts(t *testing.T) {
	src := syncSnapshotFromLiveNode(t)
	src.live.dag.ValidatorSet().AddWithStake(consensus.Hash{0xAA}, "192.0.2.9:9000", [48]byte{3}, 1000, 0, false)
	server := serveSnapshots(t, src.live)

	refused, free, err := joinFrom(t, t.TempDir(), src, server, func(c *Config) {
		c.BootstrapAddr = "192.0.2.1:9000"
		c.TrustCheckpoint = formatCheckpoint(0, [32]byte{0xDE, 0xAD})
	})
	if !errors.Is(err, errCheckpointMismatch) {
		t.Fatalf("join against another committee: %v, want errCheckpointMismatch", err)
	}
	if refused.resumesFromLocalState() {
		t.Error("a refused join would be resumed as the node's own state")
	}
	free()

	dir := t.TempDir()
	joined, free, err := joinFrom(t, dir, src, server, func(c *Config) { c.InsecureBootstrap = true })
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	if id, ok := consensus.AdoptedNetwork(joined.storage); !ok || id != src.live.cfg.Network.ID() {
		t.Errorf("adopted %x, %v, want the file's network", id[:4], ok)
	}
	key, file := joined.cfg.PrivateKey, joined.cfg.Network
	free()

	resumed, free := newFetchTestNodeAt(t, dir, key)
	defer free()
	resumed.cfg.Network, resumed.cfg.Listener = file, true
	if err := resumed.initConsensus(); err != nil {
		t.Fatalf("resume: %v", err)
	}
	defer resumed.dag.Close()

	if got := resumed.dag.LastCommittedRound(); got < src.frontier+1 {
		t.Errorf("resumed at round %d, want at least %d", got, src.frontier+1)
	}
	if got := resumed.dag.ValidatorSet(); got.Len() != 2 || got.Get(consensus.Hash{0xAA}) == nil {
		t.Errorf("resumed with %d live validators, want the snapshot's 2", got.Len())
	}
}
