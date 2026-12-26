package harness

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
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

	// liarRequestTimeout bounds one request for the rounds a Liar missed.
	liarRequestTimeout = 5 * time.Second

	// liarFetchPause separates two requests for the rounds a Liar missed.
	liarFetchPause = 200 * time.Millisecond

	// graftTimeout bounds how long a lie told in an expected vertex waits for its round.
	graftTimeout = 30 * time.Second
)

// Liar is a registered validator that says whatever a test makes it say. It holds the key
// and the address of a node of the cluster, so the others see the validator they know, and
// it speaks to them through the real network layer.
//
// It runs no consensus, but between two lies it does what is expected of a validator: one
// vertex for every round, in order, naming what it heard. That includes the rounds that
// passed while it took its place. A validator that skips rounds is at fault, and the honest
// nodes would be judged on that fault and on the lie at once.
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
	spoken uint64            // spoken is the last round it signed an expected vertex for, or skipped
	gap    uint64            // gap is how many rounds it skips after each vertex it signs
	graft  *graft            // graft is the lie waiting for the next expected vertex, if any
	alone  bool              // alone makes its expected vertices name its own one below and no other
	relay  *liarTarget       // relay is the node it passes every honest vertex on to, if any

	stories chan [2]Forged // stories receives the two vertices to sign for the next round instead of one, if any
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

	if c.liars == nil {
		c.liars = make(map[string]bool)
	}
	key := l.Pubkey()
	c.liars[hex.EncodeToString(key[:])] = true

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
	mesh.OnMessage(func(_ *network.Peer, data []byte) {
		l.hear(data)
		l.passOn(data)
	})

	if err := l.enter(n, honest); err != nil {
		_ = mesh.Close()
		return nil, err
	}

	return l, nil
}

// enter opens the Liar's place in the mesh as n and connects it to every node of honest.
func (l *Liar) enter(n *Node, honest []*Node) error {
	if err := l.net.Start(); err != nil {
		return fmt.Errorf("listen as node %d:\n%w", n.Index, err)
	}

	for _, node := range honest {
		pubkey, err := nodePubkey(node)
		if err != nil {
			return err
		}

		if _, err := l.net.Connect(node.QUICAddr); err != nil {
			return fmt.Errorf("connect to node %d:\n%w", node.Index, err)
		}
		l.targets = append(l.targets, liarTarget{node: node, pubkey: pubkey[:]})
	}

	return nil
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

	var fetched time.Time

	for {
		select {
		case <-l.done:
			return
		case <-time.After(liarPoll):
			l.speak()
		}

		if from, to, late := l.missed(); late && time.Since(fetched) > liarFetchPause {
			l.fetch(from, to)
			fetched = time.Now()
		}
	}
}

// missed returns the rounds the Liar still has to hear before it signs its next vertex,
// when the honest nodes are already past them.
func (l *Liar) missed() (from, to uint64, late bool) {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.spoken, l.round, l.round > l.spoken+1
}

// fetch asks every honest node for the vertices of a span of rounds. One that does not
// answer is passed over: the others hold the same rounds.
func (l *Liar) fetch(from, to uint64) {
	request := network.EncodeGetVertexRange(&network.GetVertexRangeRequest{From: from, To: to})

	for _, target := range l.targets {
		peer := l.net.GetPeer(target.pubkey)
		if peer == nil {
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), liarRequestTimeout)
		data, err := peer.Request(ctx, request)
		cancel()
		if err != nil {
			continue
		}

		resp, err := network.DecodeGetVertexRangeResp(data)
		if err != nil {
			continue
		}
		for _, v := range resp.Vertices {
			l.hear(v)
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

	if l.toldTwice(round, parents) {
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

	// What comes next names this vertex, unless it carries a graft: were the lie refused,
	// every later vertex would be refused with it, and the Liar silent from then on. If the
	// nodes accept it, they send it back like any other.
	if pending == nil {
		l.hear(v.Data)
		return
	}

	pending.tied <- v
}

// toldTwice signs two vertices for round when a test asked for it, and tells each to half of
// the honest nodes. It reports whether it did.
func (l *Liar) toldTwice(round uint64, parents []Link) bool {
	l.mu.Lock()
	told := l.stories
	l.stories = nil
	l.mu.Unlock()

	if told == nil {
		return false
	}

	stories := [2]Forged{l.sign(round, parents...), l.sign(round, parents...)}
	for i, target := range l.targets {
		l.tell(target, stories[i%2])
	}

	l.hear(stories[0].Data)
	told <- stories

	return true
}

// nextRound returns the round to sign an expected vertex for, with its parents and the
// graft to tie to it. It returns round zero while too few validators were heard below it.
func (l *Liar) nextRound() (round uint64, parents []Link, pending *graft) {
	l.mu.Lock()
	defer l.mu.Unlock()

	below := l.spoken
	if !l.quorumLocked(below) {
		return 0, nil, nil
	}

	l.spoken, pending, l.graft = below+1+l.gap, l.graft, nil

	return below + 1, l.parentsAt(below), pending
}

// parentsAt returns what an expected vertex names at the round below it: every vertex heard
// there, or the Liar's own when it speaks alone. The caller holds mu.
func (l *Liar) parentsAt(below uint64) []Link {
	parents := append([]Link{}, l.heard[below]...)
	if !l.alone {
		return parents
	}

	others := func(link Link) bool { return link.Producer != l.Pubkey() }

	return slices.DeleteFunc(parents, others)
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

// broadcast tells a vertex to every honest node.
func (l *Liar) broadcast(v Forged) {
	for _, target := range l.targets {
		l.tell(target, v)
	}
}

// tell sends a vertex to one node. A node that is gone or too slow misses it, as it would
// miss an honest validator's.
func (l *Liar) tell(target liarTarget, v Forged) {
	if peer := l.net.GetPeer(target.pubkey); peer != nil {
		_ = peer.Send(v.Data)
	}
}

// hear records a vertex, received from an honest node or signed by the Liar as expected of
// it. Gossiped transactions are ignored.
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
