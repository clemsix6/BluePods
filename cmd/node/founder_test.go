package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net"
	"strings"
	"testing"
	"time"

	"BluePods/internal/genesis"
	"BluePods/internal/network"
)

// testLimits are the limits of a question asked over the loopback address.
var testLimits = questionLimits{request: 500 * time.Millisecond, pause: 10 * time.Millisecond, tries: 2}

// answer is how a peer of these tests answers the requests it receives.
type answer func(request []byte) ([]byte, error)

// heldVertex is a vertex a peer holds, under the round and the producer it lists it at.
type heldVertex struct {
	round    uint64   // round is the one the peer keeps the vertex at
	producer [32]byte // producer is the one the peer keeps the vertex under
	data     []byte   // data is the serialized vertex
}

// holding answers as a node that holds the given vertices does.
func holding(vertices ...heldVertex) answer {
	return func(request []byte) ([]byte, error) {
		req, err := network.DecodeGetLastVertex(request)
		if err != nil {
			return nil, err
		}

		resp, last := &network.GetLastVertexResponse{}, uint64(0)
		for _, v := range vertices {
			if !resp.Held || v.round < resp.LowestRound {
				resp.Held, resp.LowestRound = true, v.round
			}
			if v.producer == req.Producer && v.round >= last {
				last, resp.Vertex = v.round, v.data
			}
		}

		return network.EncodeGetLastVertexResp(resp), nil
	}
}

// signedAt returns a vertex of the given round and epoch, signed by key.
func signedAt(t *testing.T, key ed25519.PrivateKey, round, epoch uint64) heldVertex {
	t.Helper()

	data, _ := buildVertexAt(t, key, round, epoch)

	return heldVertex{round, deriveOwner(key), data}
}

// history returns count vertices signed by key, perRound of them in each round from
// round 0 on.
func history(t *testing.T, key ed25519.PrivateKey, count, perRound int) []heldVertex {
	t.Helper()

	vertices := make([]heldVertex, count)
	for i := range vertices {
		vertices[i] = signedAt(t, key, uint64(i/perRound), 0)
	}

	return vertices
}

// inTheNameOf returns a vertex of the given round that names key as its producer and that
// only forger signed. Its hash is the right one for what it says.
func inTheNameOf(t *testing.T, key, forger ed25519.PrivateKey, round uint64) heldVertex {
	t.Helper()

	// An Ed25519 private key carries its public half last, which is all the builder names.
	mixed := append(bytes.Clone(forger[:ed25519.SeedSize]), key[ed25519.SeedSize:]...)

	return signedAt(t, mixed, round, 0)
}

// startPeer starts a network node that owns key and answers requests with respond.
func startPeer(t *testing.T, key ed25519.PrivateKey, respond answer) *network.Node {
	t.Helper()

	peer, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create peer: %v", err)
	}

	// The founder under test may be done before this side has finished accepting its
	// connection, and a network node must not be closed in between.
	accepted := make(chan struct{}, 8)
	peer.OnConnect(func(*network.Peer) { accepted <- struct{}{} })
	t.Cleanup(func() {
		select {
		case <-accepted:
		case <-time.After(time.Second):
		}
		peer.Close()
	})

	peer.OnRequest(func(_ *network.Peer, request []byte) ([]byte, error) { return respond(request) })
	if err := peer.Start(); err != nil {
		t.Fatalf("start peer: %v", err)
	}

	return peer
}

// founderAt returns the entry of a founder reached at the given address.
func founderAt(t *testing.T, key ed25519.PrivateKey, address string) genesis.Founder {
	t.Helper()

	founder, err := genesis.NewFounder(key, ownerOf(key), address, genesis.MinValidatorStake)
	if err != nil {
		t.Fatalf("founder: %v", err)
	}

	return founder
}

// deadAddress returns an address of this machine where no node answers. The test keeps it,
// so that no other node is given the same one meanwhile.
func deadAddress(t *testing.T) string {
	t.Helper()

	conn, err := net.ListenPacket("udp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("reserve an address: %v", err)
	}
	t.Cleanup(func() { conn.Close() })

	return conn.LocalAddr().String()
}

// firstStart returns the node of the founder owning key, over an empty directory, ready
// to ask the other founders of its file.
func firstStart(t *testing.T, key ed25519.PrivateKey, others ...genesis.Founder) *Node {
	t.Helper()

	n, _ := newFetchTestNodeAt(t, t.TempDir(), key)
	t.Cleanup(func() { n.Close() })
	n.cfg.Network = fileNetwork(t, genesis.Network{Founders: append(others, founderAt(t, key, n.network.Addr()))})

	return n
}

// requireRefusal checks that a first start was refused, that the error tells the operator
// which founder it met, at which address, what it showed and what to do, and that the
// node has built and written nothing.
func requireRefusal(t *testing.T, n *Node, err error, met genesis.Founder, shown string) {
	t.Helper()

	if err == nil {
		t.Fatal("the founder may start")
	}
	for _, want := range []string{"--bootstrap-addr", fmt.Sprintf("%x", met.Key), met.Address, shown} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refused with %q, want it to say %q", err, want)
		}
	}
	if n.dag != nil || !n.storage.Empty() {
		t.Error("the node built its engine or wrote something")
	}
}

// TestWhatForbidsAFirstStart asks three founders, one of which gives a reason not to
// start. The refusal names that one, and what it showed.
func TestWhatForbidsAFirstStart(t *testing.T) {
	own, other := testNodeKey(t), testNodeKey(t)
	mine := func(round, epoch uint64) heldVertex { return signedAt(t, own, round, epoch) }
	long := history(t, other, 600, 4)

	// Vertices listed under this node's name that it did not sign.
	tampered, unreadable, anothers := signedAt(t, other, 0, 0), mine(0, 0), signedAt(t, other, 0, 0)
	tampered.data = bytes.ReplaceAll(tampered.data, other[ed25519.SeedSize:], own[ed25519.SeedSize:])
	tampered.producer, anothers.producer = unreadable.producer, unreadable.producer
	unreadable.data = []byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0}

	const notSigned = "a vertex this node did not sign"
	for name, tc := range map[string]struct {
		respond answer // respond is what the founder answers
		shown   string // shown is what the refusal says of it
	}{
		"holds this node's round 0":            {holding(mine(0, 0)), "signed by this node's key at round 0"},
		"holds a later one, of a next epoch":   {holding(append(history(t, other, 3, 1), mine(70, 1))...), "signed by this node's key at round 70"},
		"holds it far above a long history":    {holding(append(long, mine(5000, 0))...), "signed by this node's key at round 5000"},
		"holds it early in a long history":     {holding(append(long, mine(2, 0))...), "signed by this node's key at round 2"},
		"holds several, the last one twice":    {holding(mine(0, 0), mine(36, 0), mine(36, 1)), "signed by this node's key at round 36"},
		"holds it above round 0 only":          {holding(mine(9, 0)), "signed by this node's key at round 9"},
		"runs without round 0":                 {holding(signedAt(t, other, 3, 0), signedAt(t, other, 4, 0)), "from round 3"},
		"runs without round 0 alone":           {holding(signedAt(t, other, 1, 0)), "from round 1"},
		"forges this node's vertex":            {holding(inTheNameOf(t, own, other, 0)), notSigned},
		"forges a later one, among true ones":  {holding(append(history(t, other, 3, 1), inTheNameOf(t, own, other, 5))...), notSigned},
		"forges it, and runs without round 0":  {holding(inTheNameOf(t, own, other, 5)), notSigned},
		"puts this node's name on another one": {holding(tampered), notSigned},
		"shows the vertex of another":          {holding(anothers), notSigned},
		"shows an unreadable vertex":           {holding(unreadable), notSigned},
		"answers an error":                     {func([]byte) ([]byte, error) { return nil, errors.New("no") }, "no usable answer"},
		"never answers":                        {func([]byte) ([]byte, error) { time.Sleep(3 * time.Second); return nil, nil }, "no usable answer"},
	} {
		t.Run(name, func(t *testing.T) {
			keys := []ed25519.PrivateKey{testNodeKey(t), testNodeKey(t), testNodeKey(t)}
			met := founderAt(t, keys[1], startPeer(t, keys[1], tc.respond).Addr())
			n := firstStart(t, own,
				founderAt(t, keys[0], startPeer(t, keys[0], holding()).Addr()), met,
				founderAt(t, keys[2], startPeer(t, keys[2], holding(history(t, other, 5, 1)...)).Addr()),
			)

			requireRefusal(t, n, n.askOtherFounders(testLimits), met, tc.shown)
		})
	}
}

// TestWhatAllowsAFirstStart asks a founder that shows nothing against the start.
func TestWhatAllowsAFirstStart(t *testing.T) {
	own, other := testNodeKey(t), testNodeKey(t)

	for name, respond := range map[string]answer{
		"holds nothing":                holding(),
		"runs without this node":       holding(history(t, other, 600, 4)...),
		"holds round 0 alone":          holding(signedAt(t, other, 0, 0)),
		"holds many at the same round": holding(history(t, other, 300, 300)...),
	} {
		t.Run(name, func(t *testing.T) {
			key := testNodeKey(t)
			n := firstStart(t, own, founderAt(t, key, startPeer(t, key, respond).Addr()))

			if err := n.askOtherFounders(testLimits); err != nil {
				t.Errorf("refused: %v", err)
			}
		})
	}
}

// TestAnswerAfterAFailedTry asks a founder whose first answer is lost.
func TestAnswerAfterAFailedTry(t *testing.T) {
	key, own := testNodeKey(t), testNodeKey(t)
	asked := make(chan struct{}, 1)
	peer := startPeer(t, key, func(request []byte) ([]byte, error) {
		select {
		case asked <- struct{}{}:
			return nil, errors.New("not yet")
		default:
			return holding(signedAt(t, key, 0, 0))(request)
		}
	})

	if err := firstStart(t, own, founderAt(t, key, peer.Addr())).askOtherFounders(testLimits); err != nil {
		t.Errorf("refused after one lost answer: %v", err)
	}
}

// TestAnotherKeyAtTheAddress finds someone else where a founder should be. Nothing can be
// said of that founder, and the operator is told which key answers.
func TestAnotherKeyAtTheAddress(t *testing.T) {
	stranger := testNodeKey(t)
	met := founderAt(t, testNodeKey(t), startPeer(t, stranger, holding()).Addr())
	n := firstStart(t, testNodeKey(t), met)

	requireRefusal(t, n, n.askOtherFounders(testLimits), met, fmt.Sprintf("%x", deriveOwner(stranger)))
}

// TestFounderThatCalledFirst cannot dial a founder, which has dialed this node itself. It
// is reached, by its own key, and what it holds counts.
func TestFounderThatCalledFirst(t *testing.T) {
	key, own := testNodeKey(t), testNodeKey(t)
	met := founderAt(t, key, deadAddress(t))
	n := firstStart(t, own, met)
	if err := n.network.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}

	peer := startPeer(t, key, holding(signedAt(t, own, 0, 0)))
	if _, err := peer.Connect(n.network.Addr()); err != nil {
		t.Fatalf("connect: %v", err)
	}

	requireRefusal(t, n, n.askOtherFounders(testLimits), met, "signed by this node's key at round 0")
}
