package scenarios

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// lyingScenarioSize leaves a quorum of honest stake once one validator lies.
	lyingScenarioSize = 5

	// liarIndex is the validator that lies. It is not the bootstrap, so the node every
	// client talks to stays honest.
	liarIndex = 3

	// lyingProgress is how many rounds the honest nodes must commit past an attack.
	lyingProgress = 20

	// lyingBudget is what one attack may cost: the honest nodes commit lyingProgress
	// rounds within it.
	lyingBudget = 30 * time.Second

	// verdictPoll is the period at which a node is asked again what it made of a vertex.
	verdictPoll = 200 * time.Millisecond

	// mostParents is the most parents a vertex may name (maxVertexParents in the consensus
	// package). An attack that names more is refused for that alone.
	mostParents = 8 << 10

	// largestVertex is the largest vertex a node accepts (maxVertexBytes in the consensus
	// package).
	largestVertex = 8 << 20
)

// requireTrusted fails the test unless the honest nodes hear the liar and the cluster is
// healthy with it: only then does what follows measure the lies. It returns the time the
// honest nodes need for lyingProgress rounds.
func requireTrusted(t *testing.T, c *harness.Cluster, liar *harness.Liar) time.Duration {
	t.Helper()

	requireHeard(t, c, liar)

	return requireHonestProgress(t, c)
}

// requireHeard fails the test unless every honest node stores what the liar signs from now
// on, as the word of the validator it replaces. A lie can silence the liar, and one told by
// a validator nobody hears any more proves nothing.
func requireHeard(t *testing.T, c *harness.Cluster, liar *harness.Liar) {
	t.Helper()

	replaced := c.Node(liarIndex).Journal().Events("consensus.vertex.produced")
	last, _ := replaced[len(replaced)-1].Attrs["round"].(float64)
	next := max(uint64(last), liar.Round()) + 1

	requireNoErr(t, c.WaitAll(stepCtx(t), "consensus.vertex.received",
		harness.Attr("producer", hexID(liar.Pubkey())), harness.AttrGE("round", next)))
}

// lie runs one attack as a step of t, once the honest nodes are known to hear the liar.
func lie(t *testing.T, c *harness.Cluster, liar *harness.Liar, name string, tell func(t *testing.T)) {
	t.Helper()

	t.Run(name, func(t *testing.T) {
		requireHeard(t, c, liar)
		tell(t)
	})
}

// inProgress returns the highest round a vertex can be signed for, and the vertices heard
// from the honest nodes just below it.
func inProgress(liar *harness.Liar) (round uint64, below []harness.Link) {
	own := func(l harness.Link) bool { return l.Producer == liar.Pubkey() }

	for round = liar.Round() + 1; len(below) == 0; round-- {
		below = slices.DeleteFunc(liar.Heard(round-1), own)
	}

	return round + 1, below
}

// withholdParent forges a well-formed vertex and its child, which carries size bytes of
// filler. The child waits wherever it is sent until the parent is sent too.
func withholdParent(liar *harness.Liar, size int) (parent, child harness.Forged) {
	round, below := inProgress(liar)
	parent = liar.Forge(round, below...)

	return parent, liar.ForgeHeavy(round+1, size, parent.Link)
}

// inventedParents returns count links to vertices that do not exist.
func inventedParents(count int) []harness.Link {
	links := make([]harness.Link, count)
	for i := range links {
		_, _ = rand.Read(links[i].Hash[:])
		_, _ = rand.Read(links[i].Producer[:])
	}

	return links
}

// requireStored fails the test unless every honest node stores v, at once or after waiting.
func requireStored(t *testing.T, c *harness.Cluster, v harness.Forged) {
	t.Helper()

	waitVerdict(t, c, v, func(n *harness.Node) bool { return stored(n, v) })
}

// requireNotStored fails the test if an honest node stored v.
func requireNotStored(t *testing.T, c *harness.Cluster, v harness.Forged) {
	t.Helper()

	for _, n := range c.Alive() {
		if stored(n, v) {
			t.Fatalf("node %d stored the forged vertex of round %d", n.Index, v.Round)
		}
	}
}

// stored reports whether n announced that it stored v, whether it came from another or from n.
func stored(n *harness.Node, v harness.Forged) bool {
	vertex := harness.Attr("vertex", hexID(v.Hash))

	return len(n.Journal().Events("consensus.vertex.received", vertex)) > 0 ||
		len(n.Journal().Events("consensus.vertex.produced", vertex)) > 0
}

// requireRefused fails the test unless every honest node refuses v for good, and for reason:
// a lie refused for something else leaves its own check untried.
func requireRefused(t *testing.T, c *harness.Cluster, v harness.Forged, reason string) {
	t.Helper()

	waitVerdict(t, c, v, func(n *harness.Node) bool {
		refused := n.Journal().Events("consensus.vertex.rejected", harness.Attr("vertex", hexID(v.Hash)))
		if len(refused) == 0 {
			return false
		}
		if got := refused[0].Attrs["reason"]; got != reason {
			t.Fatalf("node %d refused the forged vertex of round %d for %v, want %s", n.Index, v.Round, got, reason)
		}

		return true
	})
}

// requireWaiting fails the test unless every honest node sets v aside. A node announces it
// in its log only, by round: v must be the one vertex of its round.
func requireWaiting(t *testing.T, c *harness.Cluster, v harness.Forged) {
	t.Helper()

	round := fmt.Sprintf(`"round":%d,`, v.Round)

	waitVerdict(t, c, v, func(n *harness.Node) bool {
		log, err := os.ReadFile(filepath.Join(n.Dir, "stdout.log"))
		requireNoErr(t, err)

		for line := range strings.Lines(string(log)) {
			if strings.Contains(line, "buffered pending vertex") && strings.Contains(line, round) {
				return true
			}
		}

		return false
	})
}

// waitVerdict blocks until reached holds on every honest node, failing the test after
// stepTimeout.
func waitVerdict(t *testing.T, c *harness.Cluster, v harness.Forged, reached func(*harness.Node) bool) {
	t.Helper()

	deadline := time.Now().Add(stepTimeout)

	for _, n := range c.Alive() {
		for !reached(n) {
			if time.Now().After(deadline) {
				t.Fatalf("node %d never settled on the forged vertex of round %d", n.Index, v.Round)
			}
			time.Sleep(verdictPoll)
		}
	}
}

// requireHonestProgress fails the test unless every honest node commits lyingProgress more
// rounds within lyingBudget, and a transaction sent then gets the same verdict on all. It
// returns the time the rounds took.
func requireHonestProgress(t *testing.T, c *harness.Cluster) time.Duration {
	t.Helper()

	took := requireCommitted(t, c, highestCommitted(c)+lyingProgress)

	cli := c.Client(0)
	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 100_000)
	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")

	return took
}

// requireCommitted fails the test unless every honest node commits up to round within
// lyingBudget. It returns the time that took.
func requireCommitted(t *testing.T, c *harness.Cluster, round uint64) time.Duration {
	t.Helper()

	start := time.Now()

	for _, n := range c.Alive() {
		for committedRound(n) < round {
			if time.Since(start) > lyingBudget {
				c.Dump(t)
				t.Fatalf("node %d committed up to round %d in %v, want %d", n.Index, committedRound(n), lyingBudget, round)
			}
			time.Sleep(eventPollInterval)
		}
	}

	took := time.Since(start).Round(time.Millisecond)
	t.Logf("every honest node committed up to round %d in %v", round, took)

	return took
}

// highestCommitted returns the highest round an honest node has committed.
func highestCommitted(c *harness.Cluster) uint64 {
	var highest uint64
	for _, n := range c.Alive() {
		highest = max(highest, committedRound(n))
	}

	return highest
}

// committedRound returns the round of the last anchor n committed.
func committedRound(n *harness.Node) uint64 {
	committed := n.Journal().Events("consensus.anchor.committed")
	if len(committed) == 0 {
		return 0
	}

	round, _ := committed[len(committed)-1].Attrs["round"].(float64)

	return uint64(round)
}

// anchorOf is what a node committed at a round.
type anchorOf struct {
	hash     any // hash is the anchor's identity
	vertices any // vertices is how many vertices it applied
}

// committedAfter returns what n committed at each round above after.
func committedAfter(n *harness.Node, after uint64) map[uint64]anchorOf {
	anchors := make(map[uint64]anchorOf)
	for _, e := range n.Journal().Events("consensus.anchor.committed", harness.AttrGE("round", after+1)) {
		round, _ := e.Attrs["round"].(float64)
		anchors[uint64(round)] = anchorOf{hash: e.Attrs["anchor"], vertices: e.Attrs["vertices"]}
	}

	return anchors
}

// requireSameCommits fails the test unless the honest nodes committed the same rounds above
// after, up to the last one they all reached, each with the same anchor and as many vertices.
// It returns the most vertices one of these rounds applied.
//
// requireZeroRollback sees two nodes commit different anchors at a round. It does not see one
// pass over a round that the other commits, nor two apply unlike histories under one anchor.
func requireSameCommits(t *testing.T, c *harness.Cluster, after uint64) (most uint64) {
	t.Helper()

	reached := highestCommitted(c)
	for _, n := range c.Alive() {
		reached = min(reached, committedRound(n))
	}

	first := c.Alive()[0]
	want := committedAfter(first, after)

	for _, n := range c.Alive() {
		got := committedAfter(n, after)
		for round := after + 1; round <= reached; round++ {
			if got[round] != want[round] {
				t.Fatalf("round %d: node %d committed %v, node %d %v", round, n.Index, got[round], first.Index, want[round])
			}
			vertices, _ := got[round].vertices.(float64)
			most = max(most, uint64(vertices))
		}
	}

	return most
}
