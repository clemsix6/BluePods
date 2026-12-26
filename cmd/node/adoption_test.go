package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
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

// liveFounder runs the founder of a network, over an empty directory: it produces,
// answers, and cuts its first snapshot a moment after, so a joiner that asks right away
// finds none.
func liveFounder(t *testing.T, key ed25519.PrivateKey, file *genesis.Network) *Node {
	t.Helper()

	n, _ := newFetchTestNodeAt(t, t.TempDir(), key)
	t.Cleanup(func() { n.Close() })
	n.cfg.Network = file

	if err := n.runFound(); err != nil {
		t.Fatalf("start founder: %v", err)
	}

	return n
}

// joinFrom runs the whole sync of a node over dir, which held the state of another
// network in a former life, and returns the node and what the sync ended with.
func joinFrom(t *testing.T, dir string, upstream *Node, checkpoint string) (n *Node, free func(), err error) {
	t.Helper()

	n, free = newFetchTestNodeAt(t, dir, testNodeKey(t))
	_ = n.storage.Set([]byte("m:adoptedNetwork"), make([]byte, 32))
	if _, ok := consensus.AdoptedNetwork(n.storage); !ok {
		t.Fatal("fixture: the directory has no former life")
	}
	n.cfg.Network = upstream.cfg.Network
	n.cfg.BootstrapAddr = upstream.network.Addr()
	n.cfg.TrustCheckpoint = checkpoint
	n.syncBuffer.Store(sync.NewVertexBuffer())

	peer, err := n.network.Connect(n.cfg.BootstrapAddr)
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
	key := testNodeKey(t)
	upstream := liveFounder(t, key, loneNetwork(t, key))
	upstream.dag.ValidatorSet().AddWithStake(consensus.Hash{0xAA}, "192.0.2.9:9000", [48]byte{3}, 1000, 0, false)

	refused, free, err := joinFrom(t, t.TempDir(), upstream, formatCheckpoint(0, [32]byte{0xDE, 0xAD}))
	if !errors.Is(err, errCheckpointMismatch) {
		t.Fatalf("join against another committee: %v, want errCheckpointMismatch", err)
	}
	if start, err := refused.decideStart(); start != startSync || err != nil {
		t.Errorf("after a refused join the node starts by %v, %v, want another sync", start, err)
	}
	free()

	dir := t.TempDir()
	joined, free, err := joinFrom(t, dir, upstream, "")
	if err != nil {
		t.Fatalf("join: %v", err)
	}
	if id, ok := consensus.AdoptedNetwork(joined.storage); !ok || id != upstream.cfg.Network.ID() {
		t.Errorf("adopted %x, %v, want the file's network", id[:4], ok)
	}
	joinerKey, round := joined.cfg.PrivateKey, joined.dag.LastCommittedRound()
	free()

	resumed, free := newFetchTestNodeAt(t, dir, joinerKey)
	defer free()
	resumed.cfg.Network, resumed.cfg.Listener = upstream.cfg.Network, true
	openConsensus(t, resumed)
	defer resumed.dag.Close()

	if got := resumed.dag.LastCommittedRound(); round == 0 || got < round {
		t.Errorf("resumed at round %d, want at least %d", got, round)
	}
	if got := resumed.dag.ValidatorSet(); got.Len() != 2 || got.Get(consensus.Hash{0xAA}) == nil {
		t.Errorf("resumed with %d live validators, want the snapshot's 2", got.Len())
	}
}
