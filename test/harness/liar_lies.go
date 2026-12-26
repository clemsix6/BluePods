package harness

import (
	"crypto/ed25519"
	"errors"
	"slices"
	"sync/atomic"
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

// NameOnlyItself makes every vertex the nodes expect from the Liar name its own vertex of the
// round below, and no other, from now on.
func (l *Liar) NameOnlyItself() {
	l.mu.Lock()
	defer l.mu.Unlock()

	l.alone = true
}

// RelayTo makes the Liar pass every vertex it hears on to node index, from now on. A node cut
// off from the others then still follows them.
func (l *Liar) RelayTo(index int) {
	l.t.Helper()

	target := slices.IndexFunc(l.targets, func(target liarTarget) bool { return target.node.Index == index })
	if target < 0 {
		l.t.Fatalf("node %d is not one the liar speaks to", index)
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.relay = &l.targets[target]
}

// passOn hands what an honest node said to the node the Liar relays to, if any.
func (l *Liar) passOn(data []byte) {
	l.mu.Lock()
	target := l.relay
	l.mu.Unlock()

	if target != nil {
		l.tell(*target, Forged{Data: data})
	}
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

// GoMute makes the Liar take every request from now on and answer none, until it leaves. It
// goes on signing its vertices, so nothing else tells it from an honest validator. The
// returned function counts what node index asked it so far: a node picks whom it asks, and may
// never turn to the Liar.
func (l *Liar) GoMute(index int) (asked func() int64) {
	l.t.Helper()

	var taken atomic.Int64
	asker := l.peer(index).PublicKey()

	l.net.OnRequest(func(from *network.Peer, _ []byte) ([]byte, error) {
		if asker.Equal(from.PublicKey()) {
			taken.Add(1)
		}
		<-l.done

		return nil, errors.New("a mute validator never answers")
	})

	return taken.Load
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
