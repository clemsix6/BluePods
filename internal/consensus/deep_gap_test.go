package consensus

import "testing"

// lateNode is a node far behind its network. Its commit cursor never moves, so every round
// it fills comes from the requests a stalled cursor makes.
type lateNode struct {
	*DAG
	net     *windowNetwork // net is the history the network signs
	peer    *DAG           // peer serves the requests, and holds every round signed so far
	fetcher *peerFetcher   // fetcher carries the requests to the peer
	cursor  uint64         // cursor is the round the node's commits are stopped at
	top     uint64         // top is the last round the network has signed
}

// newLateNode returns a node that holds the rounds below lacks, commits stopped at cursor,
// while its network has signed up to top. The rounds from heard up reached it by gossip.
func newLateNode(t *testing.T, net *windowNetwork, cursor, lacks, heard, top uint64) *lateNode {
	t.Helper()

	late := &lateNode{DAG: newIngressNode(t, net.vals).DAG, net: net, peer: newIngressNode(t, net.vals).DAG, cursor: cursor}
	late.fetcher = &peerFetcher{source: late.peer, chunk: MaxRangeVertices}
	late.vertexFetcher = late.fetcher
	late.lastCommitted = cursor

	for r := uint64(0); r < heard; r++ {
		for _, b := range net.rounds[r] {
			late.peer.store.add(b.data, b.hash, r, b.producer)
			if r < lacks {
				late.store.add(b.data, b.hash, r, b.producer)
			}
		}
	}
	for r := heard; r <= top; r++ {
		late.networkSigns(r)
	}

	return late
}

// networkSigns has the network sign a round, which reaches the late node by gossip.
func (l *lateNode) networkSigns(round uint64) {
	for _, b := range l.net.rounds[round] {
		l.peer.store.add(b.data, b.hash, round, b.producer)
		l.AddVertex(b.data)
	}

	l.top = round
}

// stall runs one stalled commit tick and returns the span it asked for, if any.
func (l *lateNode) stall() (span [2]uint64, asked bool) {
	l.commitMu.Lock()
	l.onWaitStall(l.cursor)
	l.commitMu.Unlock()

	if len(l.fetcher.ranges) == 0 {
		return span, false
	}

	return l.fetcher.ranges[len(l.fetcher.ranges)-1], true
}

// holdsAll reports whether the node stores every vertex the network has signed.
func (l *lateNode) holdsAll() bool {
	for r := uint64(0); r <= l.top; r++ {
		for _, b := range l.net.rounds[r] {
			if !l.store.has(b.hash) {
				return false
			}
		}
	}

	return true
}

// TestDeepGap_LateNodeCatchesUp puts a node far behind a network that keeps signing rounds.
// It must hold them all before its requests by hash could have walked the gap one round at
// a time, even when the undecided rounds it already holds are as many vertices as a
// response carries: a few rounds of a large committee, or many of a small one.
func TestDeepGap_LateNodeCatchesUp(t *testing.T) {
	const members, gap, ticks = 4, 30, 20

	for name, c := range map[string]struct {
		cursor uint64 // cursor is the round the node's commits are stopped at
		lacks  uint64 // lacks is the first round the node holds nothing of
	}{
		"a few undecided rounds":           {cursor: 8, lacks: 11},
		"undecided rounds fill a response": {cursor: 0, lacks: MaxRangeVertices/members + 1},
		"founder without round zero":       {cursor: 0, lacks: 0},
	} {
		t.Run(name, func(t *testing.T) {
			net := newWindowNetwork(t, members, c.lacks+gap+ticks)
			late := newLateNode(t, net, c.cursor, c.lacks, c.lacks+gap-2, c.lacks+gap)

			for range ticks {
				late.stall()
				late.fetcher.serve(late.DAG)

				if late.holdsAll() {
					return
				}
				late.networkSigns(late.top + 1)
			}

			t.Fatalf("after %d ticks the node lacks round %d of a network at round %d", ticks, late.quorumFrontier(0), late.top)
		})
	}
}

// TestDeepGap_SpanStartsAtTheFirstRoundLacking pins the first round asked for: the lowest
// one without a stake quorum, whatever else the node holds of it or above.
func TestDeepGap_SpanStartsAtTheFirstRoundLacking(t *testing.T) {
	const cursor, lacks, heard, top = 8, 11, 28, 30

	net := newWindowNetwork(t, 4, top)

	for name, c := range map[string]struct {
		holds int    // holds is how many vertices of the first incomplete round the node has
		want  uint64 // want is the first round asked for
	}{
		"nothing of the round":     {holds: 0, want: lacks},
		"less than a stake quorum": {holds: 2, want: lacks},
		"a stake quorum":           {holds: 3, want: lacks + 1},
	} {
		t.Run(name, func(t *testing.T) {
			late := newLateNode(t, net, cursor, lacks, heard, top)
			for _, b := range net.rounds[lacks][:c.holds] {
				late.store.add(b.data, b.hash, lacks, b.producer)
			}

			span, asked := late.stall()
			if !asked || span[0] != c.want {
				t.Errorf("asked %v from round %d, want round %d", asked, span[0], c.want)
			}
		})
	}
}

// TestDeepGap_AnnouncedRoundNeverSizesTheSpan has a known validator sign a vertex far above
// the network. The request stays the one the node's own gap calls for.
func TestDeepGap_AnnouncedRoundNeverSizesTheSpan(t *testing.T) {
	net := newWindowNetwork(t, 4, 30)
	honest, _ := newLateNode(t, net, 8, 11, 28, 30).stall()

	late := newLateNode(t, net, 8, 11, 28, 30)
	invented := []parentLink{{hash: Hash{1}, producer: net.vals[1].pubKey}}
	late.AddVertex(buildVertexOver(t, net.vals[0], 1<<40, invented).data)

	span, asked := late.stall()
	if !asked || span != honest {
		t.Errorf("asked %v for rounds %v, want %v", asked, span, honest)
	}
	if carried := (span[1] - span[0] + 1) * uint64(len(net.vals)); carried > MaxRangeVertices {
		t.Errorf("the span holds %d vertices, one response carries %d", carried, MaxRangeVertices)
	}
}

// TestDeepGap_NothingLackingAsksNothing covers the two cases where a range would bring
// nothing: a shallow gap, and a buffered vertex under rounds the node already holds.
func TestDeepGap_NothingLackingAsksNothing(t *testing.T) {
	net := newWindowNetwork(t, 4, 40)

	shallow := newLateNode(t, net, 8, 11, 8+deepGapRangeThreshold, 8+deepGapRangeThreshold)
	if span, asked := shallow.stall(); asked {
		t.Errorf("a shallow gap asked for rounds %v", span)
	}

	full := newLateNode(t, net, 8, 40, 40, 40)
	invented := []parentLink{{hash: Hash{1}, producer: net.vals[1].pubKey}}
	full.AddVertex(buildVertexOver(t, net.vals[0], 30, invented).data)
	if span, asked := full.stall(); asked {
		t.Errorf("a node that lacks no round asked for rounds %v", span)
	}
}

// TestRoundsPerRange_CarriesWholeRounds checks that a span never holds more rounds than a
// response carries, and never less than one.
func TestRoundsPerRange_CarriesWholeRounds(t *testing.T) {
	for _, members := range []int{1, 4, 100, MaxRangeVertices, MaxRangeVertices + 1} {
		_, set := newTestValidatorSet(members)
		dag := &DAG{validators: set}

		rounds := dag.roundsPerRange(0)
		if rounds < 1 || (rounds > 1 && rounds*uint64(members) > MaxRangeVertices) {
			t.Errorf("%d members: a span of %d rounds, a response carries %d vertices", members, rounds, MaxRangeVertices)
		}
	}
}
