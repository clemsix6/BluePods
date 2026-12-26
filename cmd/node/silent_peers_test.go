package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/network"
)

// silentPeers is how many peers of these tests take requests and never answer.
const silentPeers = 2

// startSilentNode starts a network node that takes every request and answers none.
func startSilentNode(t *testing.T) *Node {
	t.Helper()

	n := newFetchTestNode(t)
	over := make(chan struct{})
	t.Cleanup(func() { close(over) })

	n.network.OnRequest(func(_ *network.Peer, _ []byte) ([]byte, error) {
		<-over
		return nil, nil
	})
	if err := n.network.Start(); err != nil {
		t.Fatalf("start silent network: %v", err)
	}

	return n
}

// connectTo connects the client to a node and returns the peer it is for the client.
func connectTo(t *testing.T, client, n *Node) *network.Peer {
	t.Helper()

	peer, err := client.network.Connect(n.network.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	return peer
}

// inOrder gives the peers one at a time in the given order, and none after that.
func inOrder(peers []*network.Peer) func() *network.Peer {
	return func() *network.Peer {
		if len(peers) == 0 {
			return nil
		}

		next := peers[0]
		peers = peers[1:]

		return next
	}
}

// TestVertexFetch_SilentPeersDelayNobodyForLong asks the silent peers first, then the one
// that holds the vertex. Its answer must come long before the silent ones time out.
func TestVertexFetch_SilentPeersDelayNobodyForLong(t *testing.T) {
	_, producer, _ := ed25519.GenerateKey(rand.Reader)
	vertex, _ := buildRound0Vertex(t, producer)
	client := newListenerClient(t, producer)

	var peers []*network.Peer
	for range silentPeers {
		peers = append(peers, connectTo(t, client, startSilentNode(t)))
	}
	peers = append(peers, connectTo(t, client, startServingNode(t, producer, vertex)))

	fetcher := client.newVertexFetcher()
	req := network.EncodeGetVertexRange(&network.GetVertexRangeRequest{})

	vertices := askInTurn(inOrder(peers), func(peer *network.Peer) [][]byte {
		return fetcher.requestRangeFrom(peer, req)
	})
	if len(vertices) != 1 {
		t.Errorf("got %d vertices, want the one the last peer holds", len(vertices))
	}
}

// TestVertexFetch_AsksWhoConnectsMeanwhile starts a search when every connected peer is
// silent. The one that holds the vertex connects a little later, and must be asked at once,
// whichever way the vertex is asked for.
func TestVertexFetch_AsksWhoConnectsMeanwhile(t *testing.T) {
	for name, fetch := range map[string]func(*meshVertexFetcher, consensus.Hash){
		"by hash":  func(f *meshVertexFetcher, hash consensus.Hash) { f.FetchVertices([]consensus.Hash{hash}) },
		"by range": func(f *meshVertexFetcher, _ consensus.Hash) { f.FetchRange(0, 0) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, producer, _ := ed25519.GenerateKey(rand.Reader)
			vertex, want := buildRound0Vertex(t, producer)
			client, server := newListenerClient(t, producer), startServingNode(t, producer, vertex)
			connectTo(t, client, startSilentNode(t))

			fetch(client.newVertexFetcher(), want)
			time.Sleep(vertexFetchPatience / 2)
			connectTo(t, client, server)

			if !waitForVertex(client, want) {
				t.Error("the vertex never came")
			}
		})
	}
}

// TestPeersInTurn_ValidatorsFirst connects strangers around a validator. It must be the
// first one given, then each stranger once.
func TestPeersInTurn_ValidatorsFirst(t *testing.T) {
	validator := startSilentNode(t)
	client := newListenerClient(t, validator.cfg.PrivateKey)
	want := connectTo(t, client, validator)

	const strangers = 5
	for range strangers {
		connectTo(t, client, startSilentNode(t))
	}

	next := client.newVertexFetcher().peersInTurn()
	if next() != want {
		t.Error("a stranger was asked before the validator")
	}

	given := map[*network.Peer]bool{want: true}
	for peer := next(); peer != nil; peer = next() {
		if given[peer] {
			t.Fatal("a peer was given twice")
		}
		given[peer] = true
	}
	if len(given) != strangers+1 {
		t.Errorf("%d peers given, want %d", len(given), strangers+1)
	}
}

// TestAskInTurn_GivesUpInTime leaves every peer silent. The peers asked at the same time
// must stay few, or one large answer would be downloaded many times over and a slow link
// would never finish any. The search must also end, for the next one to ask others.
func TestAskInTurn_GivesUpInTime(t *testing.T) {
	asked := make(chan struct{}, 100)
	over := make(chan struct{})
	defer close(over)

	start := time.Now()
	askInTurn(func() *network.Peer { return &network.Peer{} }, func(*network.Peer) [][]byte {
		asked <- struct{}{}
		<-over
		return nil
	})

	if count := len(asked); count < 3 || count > 4 {
		t.Errorf("%d peers asked before the first request timed out", count)
	}
	if took := time.Since(start); took > 2*vertexFetchTimeout {
		t.Errorf("the search lasted %v", took)
	}
}

// TestAskInTurn_NobodyHasIt has every peer answer that it holds nothing. All must have been
// asked, one right after the other.
func TestAskInTurn_NobodyHasIt(t *testing.T) {
	peers := make([]*network.Peer, 100)
	for i := range peers {
		peers[i] = &network.Peer{}
	}
	asked := make(chan struct{}, len(peers))

	start := time.Now()
	answer := askInTurn(inOrder(peers), func(*network.Peer) [][]byte {
		asked <- struct{}{}
		return nil
	})

	if answer != nil || len(asked) != len(peers) {
		t.Errorf("answer %v after asking %d peers of %d", answer, len(asked), len(peers))
	}
	if took := time.Since(start); took >= vertexFetchPatience {
		t.Errorf("asking peers that answer at once took %v", took)
	}
}
