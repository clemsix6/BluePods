package consensus

import (
	"slices"
	"sync"
	"testing"

	"BluePods/internal/types"
)

// peerFetcher answers a node's fetches from another node's store, as a mesh peer would.
type peerFetcher struct {
	mu     sync.Mutex  // mu guards the queued requests
	source *DAG        // source is the node that serves
	chunk  int         // chunk is how many vertices one range response carries
	hashes []Hash      // hashes are the vertices asked for by identity
	ranges [][2]uint64 // ranges are the round spans asked for
}

// FetchVertices queues a request by identity.
func (f *peerFetcher) FetchVertices(hashes []Hash) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.hashes = append(f.hashes, hashes...)
}

// FetchRange queues a request by round span.
func (f *peerFetcher) FetchRange(from, to uint64) {
	f.mu.Lock()
	defer f.mu.Unlock()

	f.ranges = append(f.ranges, [2]uint64{from, to})
}

// serve delivers to a node everything asked for since the last call.
func (f *peerFetcher) serve(to *DAG) {
	f.mu.Lock()
	hashes, ranges := f.hashes, f.ranges
	f.hashes, f.ranges = nil, nil
	f.mu.Unlock()

	for _, span := range ranges {
		for _, data := range f.source.store.rawRange(span[0], span[1], f.chunk) {
			to.AddVertex(data)
		}
	}

	for _, hash := range hashes {
		if data := f.source.store.getRaw(hash); data != nil {
			to.AddVertex(data)
		}
	}
}

// windowNetwork is a committee and the full history it signed, every vertex citing the
// whole round below it.
type windowNetwork struct {
	vals   []testValidator // vals is the committee
	rounds [][]builtVertex // rounds holds the vertices of each round
}

// newWindowNetwork builds the history of a committee up to the last round.
func newWindowNetwork(t *testing.T, members int, last uint64) *windowNetwork {
	t.Helper()

	vals, _ := newTestValidatorSet(members)
	net := &windowNetwork{vals: vals}

	var links []parentLink
	for r := uint64(0); r <= last; r++ {
		round := make([]builtVertex, len(vals))
		below := links
		links = nil

		for i, v := range vals {
			data := buildTestVertexWithParentLinks(t, v, r, 0, below)
			hash := hashFrom(types.GetRootAsVertex(data, 0).HashBytes())
			round[i] = builtVertex{data: data, hash: hash, producer: v.pubKey}
			links = append(links, parentLink{hash: hash, producer: v.pubKey})
		}

		net.rounds = append(net.rounds, round)
	}

	return net
}

// node returns a node of the network that never produces.
func (n *windowNetwork) node(t *testing.T, opts ...Option) *DAG {
	t.Helper()

	_, set := reuseSet(n.vals)
	dag := New(newTestStorage(t), set, nil, testSystemPod, 0, n.vals[0].privKey, nil, append([]Option{WithListenerMode()}, opts...)...)
	t.Cleanup(func() { dag.Close() })
	setEqualStake(dag, n.vals, 25)

	return dag
}

// fill stores the rounds from..to on a node, except the withheld vertices, and commits
// what they decide.
func (n *windowNetwork) fill(dag *DAG, from, to uint64, withheld ...Hash) {
	n.store(dag, from, to, withheld...)
	dag.updateRound(to)
	dag.checkCommits()
}

// store stores the rounds from..to on a node, except the withheld vertices.
func (n *windowNetwork) store(dag *DAG, from, to uint64, withheld ...Hash) {
	for r := from; r <= to; r++ {
		for _, b := range n.rounds[r] {
			if !slices.Contains(withheld, b.hash) {
				dag.store.add(b.data, b.hash, r, b.producer)
			}
		}
	}
}

// neverApplied counts the vertices of the rounds the source committed that the source
// applied and the node did not.
func (n *windowNetwork) neverApplied(source, node *DAG, from uint64) int {
	missing := 0
	for r := from; r < source.LastCommittedRound(); r++ {
		for _, b := range n.rounds[r] {
			if source.store.committedVertices[b.hash] && !node.store.committedVertices[b.hash] {
				missing++
			}
		}
	}

	return missing
}

// TestSnapshot_JoinerAppliesWhatItsSourceApplies joins a node from a source whose
// commits stopped on a vertex it received late. Once both hold everything, the joiner
// must have applied every vertex its source applied, however far the source's commits
// trailed its rounds when the snapshot was taken.
func TestSnapshot_JoinerAppliesWhatItsSourceApplies(t *testing.T) {
	const (
		history = 100 // history is the window asked for
		cut     = 160 // cut is the source's round when the snapshot is taken
		last    = 190 // last is the final round of the history
	)

	net := newWindowNetwork(t, 4, last)

	for name, lateAt := range map[string]uint64{
		"source trails by more than the window": 20,
		"source trails within the window":       120,
		"source is up to date":                  cut,
	} {
		t.Run(name, func(t *testing.T) {
			late := net.rounds[lateAt][0]
			source := net.node(t)
			net.fill(source, 0, cut, late.hash)

			snapshot := source.ExportConsistentCut(history)
			defer snapshot.DBSnapshot.Close()

			joiner := net.node(t, WithLastCommittedRound(lastDecidedRound(snapshot.Cursor)), WithImportData(snapshot.Vertices, nil))
			net.fill(source, lateAt, last)
			net.catchUp(joiner, source, cut)

			if got, want := joiner.LastCommittedRound(), source.LastCommittedRound(); got != want {
				t.Fatalf("the joiner stopped at round %d, its source at %d", got, want)
			}
			if n := net.neverApplied(source, joiner, snapshot.Cursor); n > 0 {
				t.Fatalf("the joiner never applied %d vertices its source applied", n)
			}
		})
	}
}

// catchUp delivers to a joiner the rounds signed after its snapshot, then answers its
// fetches until it has committed as far as its source.
func (n *windowNetwork) catchUp(joiner, source *DAG, cut uint64) {
	fetcher := &peerFetcher{source: source, chunk: 256}
	joiner.SetVertexFetcher(fetcher)

	for _, round := range n.rounds[cut+1:] {
		for _, b := range round {
			joiner.AddVertex(b.data)
		}
	}

	for range 300 {
		joiner.checkCommits()
		fetcher.serve(joiner)

		if joiner.LastCommittedRound() == source.LastCommittedRound() {
			return
		}
	}
}

// TestSnapshot_WindowStart pins the first round a snapshot carries: it holds every round
// left to decide and the history asked for below them, down to round zero at most.
func TestSnapshot_WindowStart(t *testing.T) {
	const top = 30

	net := newWindowNetwork(t, 4, top)

	for name, c := range map[string]struct {
		lateAt  uint64 // lateAt is the round of the vertex the source's commits stop on
		history uint64 // history is the window asked for
	}{
		"commits trail by more than the window": {lateAt: 20, history: 5},
		"commits trail by the whole history":    {lateAt: 0, history: 5},
		"commits shorter than the window":       {lateAt: 3, history: 5},
		"window longer than the history":        {lateAt: 20, history: 100},
		"commits up to date":                    {lateAt: top, history: 5},
	} {
		t.Run(name, func(t *testing.T) {
			source := net.node(t)
			net.fill(source, 0, top, net.rounds[c.lateAt][0].hash)

			snapshot := source.ExportConsistentCut(c.history)
			defer snapshot.DBSnapshot.Close()

			want := snapshot.Cursor - min(snapshot.Cursor, c.history)
			if got := snapshot.Vertices[0].Round; got != want {
				t.Errorf("first exported round %d, want %d (cursor %d)", got, want, snapshot.Cursor)
			}
			if got := snapshot.Vertices[len(snapshot.Vertices)-1].Round; got != top {
				t.Errorf("last exported round %d, want %d", got, top)
			}
		})
	}
}
