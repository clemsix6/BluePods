package harness

import (
	"context"
	"crypto/ed25519"
	"time"

	"BluePods/internal/network"
)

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

// Skip makes the Liar sign nothing for its next rounds, then take part again without ever
// going back to them. It returns the first and the last of these rounds.
func (l *Liar) Skip(rounds uint64) (first, last uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	first = l.spoken + 1
	l.spoken += rounds

	return first, l.spoken
}

// SkipAfterEach makes the Liar sign nothing for that many rounds after each vertex every
// node expects from it, from now on.
func (l *Liar) SkipAfterEach(rounds uint64) {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.gap = rounds
}

// Round returns the highest round heard, from an honest node or in the Liar's own vertices.
func (l *Liar) Round() uint64 {
	l.mu.Lock()
	defer l.mu.Unlock()

	return l.round
}

// Heard returns the vertices known at round, the Liar's own included, in the order they came.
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

// TellTwoStories makes the Liar sign two vertices for its next round instead of one, and
// tell each to half of the honest nodes. It returns them.
func (l *Liar) TellTwoStories() [2]Forged {
	l.t.Helper()

	told := make(chan [2]Forged, 1)

	l.mu.Lock()
	l.stories = told
	l.mu.Unlock()

	select {
	case stories := <-told:
		return stories
	case <-time.After(graftTimeout):
		l.t.Fatalf("the honest nodes completed no round in %v: nothing to tell two stories of", graftTimeout)
		return [2]Forged{}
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
