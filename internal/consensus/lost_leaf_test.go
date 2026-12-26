package consensus

import (
	"fmt"
	"testing"
	"time"
)

// lossyRing is a committee with a silent member, so every round needs the vertex of each
// of the others. In one round, each node's vertex is lost on its way to the next node.
type lossyRing struct {
	nodes     []*ingressNode // nodes are the members that sign
	lostRound uint64         // lostRound is the round whose vertices are lost once
	lost      map[int]bool   // lost marks the nodes whose vertex was lost already
}

// newLossyRing builds the nodes, one member of the committee staying silent.
func newLossyRing(t *testing.T, lostRound uint64) *lossyRing {
	t.Helper()

	members, _ := newTestValidatorSet(4)
	ring := &lossyRing{lostRound: lostRound, lost: make(map[int]bool)}

	for _, v := range members[:3] {
		node := newIngressNode(t, members)
		node.privKey, node.pubKey = v.privKey, v.pubKey
		ring.nodes = append(ring.nodes, node)
	}

	return ring
}

// turn has every node produce once, or announce its last vertex again, then recover what it
// knows it lacks.
func (r *lossyRing) turn() {
	for i, node := range r.nodes {
		node.lastRebroadcast = time.Time{} // as if a liveness interval had passed

		// A node also produces when a vertex reaches it, and nothing here would carry that.
		node.listenerMode = false
		produced := node.produceVertex()
		node.listenerMode = true

		for _, data := range produced {
			r.send(i, data)
		}
	}

	for i, node := range r.nodes {
		node.decide()
		node.fetchFrom(r.nodes[(i+1)%len(r.nodes)])
	}
}

// send delivers a node's vertex to the others, except the one that is lost.
func (r *lossyRing) send(from int, data []byte) {
	next := (from + 1) % len(r.nodes)

	for to, peer := range r.nodes {
		if to == from {
			continue
		}
		if to == next && !r.lost[from] && r.nodes[from].store.get(vertexHashOf(data)).Round() == r.lostRound {
			r.lost[from] = true
			continue
		}

		peer.AddVertex(data)
	}
}

// TestProduction_LostVertexIsAnnouncedAgain loses the vertices of one round. Nobody can
// build the vertex that would name them, so their producers have to announce them again,
// the founding round included: a network that lost it would never start.
func TestProduction_LostVertexIsAnnouncedAgain(t *testing.T) {
	for _, lostRound := range []uint64{0, 1, 2} {
		t.Run(fmt.Sprintf("round %d", lostRound), func(t *testing.T) {
			ring := newLossyRing(t, lostRound)
			for range 20 {
				ring.turn()
			}

			if len(ring.lost) != len(ring.nodes) {
				t.Fatalf("%d vertices were lost, want one per node", len(ring.lost))
			}
			for i, node := range ring.nodes {
				if got := node.lastProducedRound.Load(); got <= lostRound+1 {
					t.Errorf("node %d stopped at round %d", i, got)
				}
			}
		})
	}
}

// TestProduction_NothingSignedAnnouncesNothing checks that a node that holds the founding
// round without having signed it has no vertex of its own to announce.
func TestProduction_NothingSignedAnnouncesNothing(t *testing.T) {
	members, _ := newTestValidatorSet(4)
	node := newIngressNode(t, members)
	buildVertexOver(t, members[1], 0, nil).deliverTo(node)

	if leaves := node.frontierLeafToRebroadcast(); len(leaves) > 0 {
		t.Errorf("a node that signed nothing announced %d vertices", len(leaves))
	}
}

// TestProduction_LastVertexIsAnnouncedAtAPace asks a stuck node for its last vertex twice in
// a row. Every arrival can trigger production, so an announcement each time would be a storm.
func TestProduction_LastVertexIsAnnouncedAtAPace(t *testing.T) {
	members, _ := newTestValidatorSet(4)
	node := newIngressNode(t, members)
	if len(node.produce()) != 1 {
		t.Fatal("setup: the node did not produce")
	}

	node.lastRebroadcast = time.Time{}
	if leaves := node.frontierLeafToRebroadcast(); len(leaves) != 1 {
		t.Fatalf("announced %d vertices, want its last one", len(leaves))
	}
	if leaves := node.frontierLeafToRebroadcast(); len(leaves) != 0 {
		t.Error("announced its last vertex twice in a row")
	}

	node.lastRebroadcast = time.Now().Add(-livenessTimeout)
	if leaves := node.frontierLeafToRebroadcast(); len(leaves) != 1 {
		t.Error("stayed silent once the interval had passed")
	}
}
