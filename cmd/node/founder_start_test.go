package main

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
)

// unreachableWait is above what a founder waits for one that does not answer, and far
// below what an operator would take for a node that hangs.
const unreachableWait = 12 * time.Second

// foundTogether starts the first founders of a network of size equal ones, all at the
// same moment and each over an empty directory. The others stay down.
func foundTogether(t *testing.T, size, started int) []*Node {
	t.Helper()

	nodes, founders := make([]*Node, size), make([]genesis.Founder, size)
	for i := range nodes {
		nodes[i], _ = newFetchTestNodeAt(t, t.TempDir(), testNodeKey(t))
		t.Cleanup(func() { nodes[i].Close() })
		founders[i] = founderAt(t, nodes[i].cfg.PrivateKey, nodes[i].network.Addr())
	}
	file := fileNetwork(t, genesis.Network{Founders: founders})

	var wg sync.WaitGroup
	errs := make([]error, started)
	for i, n := range nodes[:started] {
		n.cfg.Network = file
		wg.Go(func() { errs[i] = n.runFound() })
	}
	wg.Wait()

	if err := errors.Join(errs...); err != nil {
		t.Fatalf("start together: %v", err)
	}

	return nodes[:started]
}

// TestFoundersStartTogether has founders ask each other at the same moment. Each answers
// that it holds nothing while it asks, so all start, go on together, and know each other
// once, whichever dialed.
func TestFoundersStartTogether(t *testing.T) {
	for name, tc := range map[string]struct {
		size, started int           // size is how many founders the file has, started how many are up
		within        time.Duration // within bounds how long they take to start
	}{
		"two":               {2, 2, 4 * time.Second},
		"four":              {4, 4, 4 * time.Second},
		"four, one missing": {4, 3, unreachableWait},
	} {
		t.Run(name, func(t *testing.T) {
			began := time.Now()
			nodes := foundTogether(t, tc.size, tc.started)
			took := time.Since(began)
			t.Logf("started after %s", took)
			if took > tc.within {
				t.Errorf("started after %s, want less than %s", took, tc.within)
			}

			for _, n := range nodes {
				waitForCommit(t, n.dag, 0, 3)
				if got := n.network.ConnectedPeers(); got != tc.started-1 {
					t.Errorf("%d peers, want %d", got, tc.started-1)
				}
			}
		})
	}
}

// TestLoneFounderAsksNobody starts the only founder of a file, at an address it cannot
// reach itself. It waits for nothing.
func TestLoneFounderAsksNobody(t *testing.T) {
	n := firstStart(t, testNodeKey(t))
	n.cfg.Network = fileNetwork(t, genesis.Network{Founders: []genesis.Founder{founderAt(t, n.cfg.PrivateKey, deadAddress(t))}})

	began := time.Now()
	if err := n.runFound(); err != nil {
		t.Fatalf("start: %v", err)
	}
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("started after %s", took)
	}
}

// TestFirstFounderUpStarts starts a founder while no other is up.
func TestFirstFounderUpStarts(t *testing.T) {
	n := firstStart(t, testNodeKey(t), founderAt(t, testNodeKey(t), deadAddress(t)), founderAt(t, testNodeKey(t), deadAddress(t)))

	began := time.Now()
	if err := n.runFound(); err != nil {
		t.Fatalf("start: %v", err)
	}
	t.Logf("started after %s", time.Since(began))
	if took := time.Since(began); took > unreachableWait {
		t.Errorf("started after %s, want less than %s", took, unreachableWait)
	}
	if _, ok := consensus.AdoptedNetwork(n.storage); !ok {
		t.Error("the genesis was not written")
	}
}

// launchable returns the configuration of a founder that runs the real system pod. The
// test completes its network with the other founders.
func launchable(t *testing.T, key ed25519.PrivateKey) *Config {
	t.Helper()

	return launchConfig(t, key, genesis.Network{Founders: []genesis.Founder{founderEntry(t, key, genesis.MinValidatorStake)}})
}

// TestLostFounderIsRefused runs two founders, then starts one again over an empty
// directory, then over its own. The first start is refused by the vertices the other
// holds, and the second asks nobody.
func TestLostFounderIsRefused(t *testing.T) {
	cfg, other := launchable(t, testNodeKey(t)), launchable(t, testNodeKey(t))
	nodes, founders := make([]*Node, 2), make([]genesis.Founder, 2)
	for i, c := range []*Config{cfg, other} {
		n, err := NewNode(c)
		if err != nil {
			t.Fatalf("create node: %v", err)
		}
		nodes[i], founders[i] = n, founderAt(t, c.PrivateKey, n.network.Addr())
	}

	// The addresses are known once the nodes are created, and read when they start.
	cfg.Network = fileNetwork(t, genesis.Network{SystemPod: cfg.Network.SystemPod, Founders: founders})
	other.Network = cfg.Network

	var wg sync.WaitGroup
	for _, n := range nodes {
		wg.Go(func() {
			if err := n.goLive(); err != nil {
				t.Errorf("start: %v", err)
			}
		})
	}
	wg.Wait()
	t.Cleanup(func() { nodes[1].Close() })
	for _, n := range nodes {
		waitForCommit(t, n.dag, 0, 2)
	}
	nodes[0].Close()

	again := *cfg
	again.DataPath = filepath.Join(t.TempDir(), "data")
	n, err := NewNode(&again)
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	_, last, ok := consensus.VertexAuthor(nodes[1].dag.LastVertexOf(n.myPubkey()))
	if !ok || last == 0 {
		t.Fatalf("fixture: the other founder holds this one up to round %d, %v", last, ok)
	}
	err = n.goLive()
	requireRefusal(t, n, err, founders[1], fmt.Sprintf("signed by this node's key at round %d", last))
	n.Close()

	resumed := startNode(t, cfg)
	waitForCommit(t, resumed.dag, resumed.dag.LastCommittedRound(), 2)
}

// askingFounder launches a founder whose only peer keeps its answer until release is
// called. It returns once the question reached that peer; done then gives what the start
// ended with. The caller closes the node.
func askingFounder(t *testing.T, cfg *Config, key ed25519.PrivateKey) (n *Node, peer *network.Node, release func(), done chan error) {
	t.Helper()

	asked, released := make(chan struct{}, 8), make(chan struct{})
	release = sync.OnceFunc(func() { close(released) })
	t.Cleanup(release)
	peer = startPeer(t, key, func(request []byte) ([]byte, error) {
		asked <- struct{}{}
		<-released
		return holding()(request)
	})

	entry := founderAt(t, cfg.PrivateKey, "192.0.2.1:9000")
	entry.Stake *= 1000
	cfg.Network = fileNetwork(t, genesis.Network{
		SystemPod: cfg.Network.SystemPod,
		Founders:  []genesis.Founder{entry, founderAt(t, key, peer.Addr())},
	})

	n, err := NewNode(cfg)
	if err != nil {
		t.Fatalf("create node: %v", err)
	}

	done = make(chan error, 1)
	go func() { done <- n.goLive() }()
	select {
	case <-asked:
	case <-time.After(requestTestTimeout):
		n.Close()
		t.Fatal("the founder asked nothing")
	}

	return n, peer, release, done
}

// TestNothingEntersDuringTheQuestion sends a founder that is still asking all that makes
// a running node sign or keep something. Nothing is kept, the node goes on, and what a
// peer then repeats is taken as if it came for the first time.
func TestNothingEntersDuringTheQuestion(t *testing.T) {
	key := testNodeKey(t)
	cfg := launchable(t, testNodeKey(t))
	cfg.Faucet = true
	n, peer, release, done := askingFounder(t, cfg, key)
	defer n.Close()

	owner := deriveOwner(cfg.PrivateKey)
	tx := genesis.BuildSplitTx(cfg.PrivateKey, n.systemPod, genesis.GenesisCoinID(owner), 1, owner, 10, genesis.NewTerms(0))
	inner, _, err := innerTx(tx)
	if err != nil {
		t.Fatalf("fixture: %v", err)
	}
	txHash := [32]byte(inner.HashBytes())
	vertex, vertexHash := buildRound0Vertex(t, key)

	ctx, cancel := context.WithTimeout(context.Background(), requestTestTimeout)
	defer cancel()
	link := peer.GetPeer(n.network.PublicKey())
	for name, request := range map[string][]byte{
		"submission": network.EncodeSubmitTx(&network.SubmitTxRequest{Body: tx}),
		"faucet":     network.EncodeFaucet(&network.FaucetRequest{Pubkey: owner, Amount: 10}),
		"status":     network.EncodeStatus(),
		"nothing":    {},
	} {
		if resp, err := link.Request(ctx, request); err == nil {
			t.Errorf("%s: answered %x", name, resp)
		}
		sendAnonymously(ctx, t, n.network.Addr(), request)
	}
	for _, gossip := range [][]byte{network.EncodeGossipTx(tx), vertex} {
		if err := link.Send(gossip); err != nil {
			t.Fatalf("gossip: %v", err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if !n.storage.Empty() {
		t.Error("something was written during the question")
	}

	release()
	if err := <-done; err != nil {
		t.Fatalf("start: %v", err)
	}
	waitForCommit(t, n.dag, 0, 3)
	if state, _ := n.txIndex.get(txHash); state != network.TxStateUnknown {
		t.Errorf("the transaction received during the question has state %d", state)
	}
	if n.dag.VertexBytes(vertexHash) != nil {
		t.Error("the vertex received during the question was kept")
	}

	if err := link.Send(vertex); err != nil {
		t.Fatalf("gossip: %v", err)
	}
	if !waitForVertex(n, vertexHash) {
		t.Error("the vertex sent again was not taken")
	}
}

// TestKilledDuringTheQuestion stops a founder that is still asking. Its directory holds
// nothing, so it starts again as if for the first time.
func TestKilledDuringTheQuestion(t *testing.T) {
	cfg := launchable(t, testNodeKey(t))
	key := testNodeKey(t)
	n, _, release, done := askingFounder(t, cfg, key)

	n.Close()
	release()
	if err := <-done; err == nil {
		t.Fatal("fixture: the node started, it was not stopped during the question")
	}
	if _, err := os.Stat(cfg.DataPath); err != nil {
		t.Fatalf("data directory: %v", err)
	}
	if kept := contentOf(t, cfg.DataPath+"/db"); len(kept) != 0 {
		t.Errorf("%d keys left behind", len(kept))
	}

	again := startNode(t, cfg)
	if again.start != startFound {
		t.Errorf("started by %v, want the network file", again.start)
	}
	waitForCommit(t, again.dag, 0, 2)
}
