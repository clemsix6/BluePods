package harness

import (
	"context"
	"crypto/ed25519"
	"fmt"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

const (
	// liarPoll is the period at which a Liar looks for a round it can sign a vertex for.
	liarPoll = 5 * time.Millisecond

	// liarRequestTimeout bounds one question a Liar asks a node.
	liarRequestTimeout = 5 * time.Second

	// graftTimeout bounds how long a graft waits for a round to be tied to.
	graftTimeout = 30 * time.Second
)

// Liar is a registered validator that says whatever a test makes it say. It holds the key
// and the address of a node of the cluster, so the others see the validator they know, and
// it speaks to them through the real network layer.
//
// It runs no consensus, but between two lies it does what is expected of a validator: one
// vertex per round, naming what it heard. A silent validator is another fault than a lying
// one, and the honest nodes would be judged on both at once.
type Liar struct {
	t       *testing.T         // t is the owning test
	key     ed25519.PrivateKey // key is the impersonated validator's
	net     *network.Node      // net is its place in the mesh
	targets []liarTarget       // targets are the nodes it lies to
	done    chan struct{}      // done is closed to end its part in the rounds
	parted  sync.WaitGroup     // parted waits for that end

	mu     sync.Mutex        // mu guards the fields below, written as vertices arrive
	heard  map[uint64][]Link // heard holds the vertices received, by round
	round  uint64            // round is the highest round heard
	anchor anchor            // anchor is the one of the last vertex heard at that round
	clock  uint64            // clock is the last timestamp signed, never signed twice
	spoken uint64            // spoken is the last round it signed an expected vertex for
	graft  *graft            // graft is the lie waiting for the next expected vertex, if any
}

// liarTarget is one node a Liar speaks to.
type liarTarget struct {
	node   *Node             // node is the honest node
	pubkey ed25519.PublicKey // pubkey is its identity in the mesh
}

// graft is a vertex to tie to the rounds in progress.
type graft struct {
	root Forged      // root is the vertex at the bottom of the private chain
	tied chan Forged // tied receives the expected vertex that names the top of the chain
}

// Impersonate stops node i and puts a Liar in its place, connected to every other node.
// The cluster keeps its committee: the validator is still registered and staked. The Liar
// leaves before the teardown checks, which then judge the honest nodes alone.
func (c *Cluster) Impersonate(i int) *Liar {
	c.t.Helper()

	n := c.Node(i)
	if err := n.Stop(); err != nil {
		c.t.Fatalf("stop node %d: %v", i, err)
	}

	l, err := newLiar(c.t, n, c.Alive())
	if err != nil {
		c.t.Fatalf("impersonate node %d: %v", i, err)
	}
	c.t.Cleanup(l.leave)

	l.parted.Add(1)
	go l.takePart()

	return l
}

// newLiar enters the mesh as n and connects to every node of honest.
func newLiar(t *testing.T, n *Node, honest []*Node) (*Liar, error) {
	key, err := os.ReadFile(n.KeyPath)
	if err != nil {
		return nil, fmt.Errorf("read key of node %d:\n%w", n.Index, err)
	}

	mesh, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: n.QUICAddr})
	if err != nil {
		return nil, fmt.Errorf("take the place of node %d in the mesh:\n%w", n.Index, err)
	}

	l := &Liar{t: t, key: key, net: mesh, done: make(chan struct{}), heard: make(map[uint64][]Link), spoken: lastProduced(n)}
	mesh.OnMessage(func(_ *network.Peer, data []byte) { l.hear(data) })

	if err := mesh.Start(); err != nil {
		return nil, fmt.Errorf("listen as node %d:\n%w", n.Index, err)
	}

	for _, node := range honest {
		pubkey, err := nodePubkey(node)
		if err != nil {
			return nil, err
		}

		if _, err := mesh.Connect(node.QUICAddr); err != nil {
			return nil, fmt.Errorf("connect to node %d:\n%w", node.Index, err)
		}
		l.targets = append(l.targets, liarTarget{node: node, pubkey: pubkey[:]})
	}

	return l, nil
}

// lastProduced returns the last round n signed a vertex for. The Liar starts above it: a
// second vertex for the same round is a lie of its own, told only when a test asks for it.
func lastProduced(n *Node) uint64 {
	var last uint64
	for _, e := range n.Journal().Events("consensus.vertex.produced") {
		if round, ok := toFloat64(e.Attrs["round"]); ok {
			last = max(last, uint64(round))
		}
	}

	return last
}

// leave ends the Liar's part and its connections.
func (l *Liar) leave() {
	close(l.done)
	l.parted.Wait()
	_ = l.net.Close()
}

// takePart signs the expected vertex of each round until the Liar leaves.
func (l *Liar) takePart() {
	defer l.parted.Done()

	for {
		select {
		case <-l.done:
			return
		case <-time.After(liarPoll):
			l.speak()
		}
	}
}

// speak sends the expected vertex of the next round once enough validators were heard in
// the round below. A pending graft goes with it: its chain is sent first, and the vertex
// names the top of the chain among its parents.
func (l *Liar) speak() {
	round, parents, pending := l.nextRound()
	if round == 0 {
		return
	}

	if pending != nil {
		top := pending.root
		for top.Round < round-1 {
			l.broadcast(top)
			top = l.sign(top.Round+1, top.Link)
		}
		l.broadcast(top)
		parents = append(parents, top.Link)
	}

	v := l.sign(round, parents...)
	l.broadcast(v)

	if pending != nil {
		pending.tied <- v
	}
}

// nextRound returns the round to sign an expected vertex for, with its parents and the
// graft to tie to it. It returns round zero when no round is ready.
func (l *Liar) nextRound() (round uint64, parents []Link, pending *graft) {
	l.mu.Lock()
	defer l.mu.Unlock()

	for below := l.round; below >= l.spoken && below > 0; below-- {
		if !l.quorumLocked(below) {
			continue
		}

		l.spoken, pending, l.graft = below+1, l.graft, nil

		return below + 1, append([]Link{}, l.heard[below]...), pending
	}

	return 0, nil, nil
}

// quorumLocked reports whether more than two thirds of the committee were heard at round,
// counted by head: the cluster stakes every validator alike.
func (l *Liar) quorumLocked(round uint64) bool {
	producers := make(map[[32]byte]bool)
	for _, link := range l.heard[round] {
		producers[link.Producer] = true
	}

	committee := len(l.targets) + 1

	return 3*len(producers) > 2*committee
}

// sign forges a vertex that vouches for the same committed state as the last honest vertex
// heard: its parents and its round are then the only things a node can hold against it.
func (l *Liar) sign(round uint64, parents ...Link) Forged {
	return forge(l.key, l.content(round, parents))
}

// content returns what a vertex at round naming parents says, under a timestamp never
// signed before.
func (l *Liar) content(round uint64, parents []Link) vertexContent {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.clock = max(l.clock+1, uint64(time.Now().UnixNano()))

	return vertexContent{round: round, timestamp: l.clock, anchor: l.anchor, parents: parents}
}

// broadcast sends a vertex to every honest node. A node that is gone or too slow misses
// it, as it would miss an honest validator's.
func (l *Liar) broadcast(v Forged) {
	for _, target := range l.targets {
		if peer := l.net.GetPeer(target.pubkey); peer != nil {
			_ = peer.Send(v.Data)
		}
	}
}

// hear records a vertex received from an honest node, the Liar's own included when a node
// relays it. Gossiped transactions are ignored.
func (l *Liar) hear(data []byte) {
	if _, isTx := network.DecodeGossipTx(data); isTx {
		return
	}

	v := types.GetRootAsVertex(data, 0)
	link := Link{Hash: [32]byte(v.HashBytes()), Producer: [32]byte(v.ProducerBytes())}

	l.mu.Lock()
	defer l.mu.Unlock()

	if slices.Contains(l.heard[v.Round()], link) {
		return
	}
	l.heard[v.Round()] = append(l.heard[v.Round()], link)

	if v.Round() >= l.round {
		l.round = v.Round()
		l.anchor = anchor{
			epoch:         v.Epoch(),
			frontierRound: v.FrontierRound(),
			indexRoot:     [32]byte(v.IndexRootBytes()),
		}
	}
}

// Pubkey returns the identity of the validator the Liar passes for.
func (l *Liar) Pubkey() [32]byte {
	return [32]byte(l.key.Public().(ed25519.PublicKey))
}

// Forge signs a vertex at round naming parents, whatever they are. Nothing is sent.
func (l *Liar) Forge(round uint64, parents ...Link) Forged {
	return l.sign(round, parents...)
}

// ForgeHeavy signs a vertex like Forge, filled with a transaction of size bytes that no
// node will execute.
func (l *Liar) ForgeHeavy(round uint64, size int, parents ...Link) Forged {
	content := l.content(round, parents)
	content.filler = make([]byte, size)

	return forge(l.key, content)
}

// Round returns the highest round heard from an honest node.
func (l *Liar) Round() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.round
}

// Heard returns the vertices received at round, in the order they came.
func (l *Liar) Heard(round uint64) []Link {
	l.mu.Lock()
	defer l.mu.Unlock()

	return append([]Link{}, l.heard[round]...)
}

// Send sends the vertices to every honest node, in order.
func (l *Liar) Send(vertices ...Forged) {
	l.t.Helper()

	for _, target := range l.targets {
		l.SendTo(target.node.Index, vertices...)
	}
}

// SendTo sends the vertices to node index alone. A lie that does not leave proves nothing,
// so a failed send fails the test.
func (l *Liar) SendTo(index int, vertices ...Forged) {
	l.t.Helper()

	for _, v := range vertices {
		if err := l.peer(index).Send(v.Data); err != nil {
			l.t.Fatalf("send a vertex of round %d to node %d: %v", v.Round, index, err)
		}
	}
}

// Graft pulls root into the history the honest nodes are building. It sends root, a chain
// of single-parent vertices on top of it up to the round in progress, and names the top of
// the chain in the vertex every node expects from this validator. It returns that vertex.
func (l *Liar) Graft(root Forged) Forged {
	l.t.Helper()

	g := &graft{root: root, tied: make(chan Forged, 1)}

	l.mu.Lock()
	l.graft = g
	l.mu.Unlock()

	select {
	case v := <-g.tied:
		return v
	case <-time.After(graftTimeout):
		l.t.Fatalf("the honest nodes completed no round in %v: nothing to tie the vertex to", graftTimeout)
		return Forged{}
	}
}

// Holds reports whether node index has stored a vertex, by asking it. A node announces a
// vertex it stores at once, but not one it first set aside, so its events cannot tell.
func (l *Liar) Holds(index int, hash [32]byte) bool {
	l.t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), liarRequestTimeout)
	defer cancel()

	data, err := l.peer(index).Request(ctx, network.EncodeGetVertex(&network.GetVertexRequest{Hash: hash}))
	if err != nil {
		l.t.Fatalf("ask node %d for a vertex: %v", index, err)
	}

	resp, err := network.DecodeGetVertexResp(data)
	if err != nil {
		l.t.Fatalf("read the answer of node %d: %v", index, err)
	}

	return resp.Found
}

// peer returns the connection to node index, failing the test when there is none.
func (l *Liar) peer(index int) *network.Peer {
	l.t.Helper()

	for _, target := range l.targets {
		if target.node.Index != index {
			continue
		}

		if peer := l.net.GetPeer(target.pubkey); peer != nil {
			return peer
		}
		l.t.Fatalf("the liar lost its connection to node %d", index)
	}

	l.t.Fatalf("node %d is not one the liar speaks to", index)

	return nil
}
