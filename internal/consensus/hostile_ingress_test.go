package consensus

import (
	"fmt"
	"slices"
	"testing"

	"BluePods/internal/types"
)

// storedLinks returns links to every vertex the node holds at the round, which is
// exactly what an honest producer cites in the next one.
func storedLinks(dag *DAG, round uint64) []parentLink {
	var links []parentLink
	for _, h := range dag.store.getByRound(round) {
		links = append(links, parentLink{hash: h, producer: extractProducer(dag.store.get(h))})
	}

	return links
}

// ingestRound delivers one round of vertices through AddVertex, each citing every
// vertex the node held at the previous round.
func ingestRound(t *testing.T, dag *DAG, vals []testValidator, round uint64) {
	t.Helper()

	var links []parentLink
	if round > 0 {
		links = storedLinks(dag, round-1)
	}

	for _, v := range vals {
		if !dag.AddVertex(buildTestVertexWithParentLinks(t, v, round, 0, links)) {
			t.Fatalf("round %d: honest vertex refused", round)
		}
	}
}

// TestIngress_ForgedCopyNeverDisplacesTheVertex delivers a forged copy of a vertex
// before the vertex itself, while its producer has yet to register. The copy carries
// the genuine identity, so a node that sets it aside unchecked refuses the genuine
// bytes as a duplicate and loses them when the producer becomes known.
func TestIngress_ForgedCopyNeverDisplacesTheVertex(t *testing.T) {
	cases := []struct {
		name  string
		forge func(t *testing.T, genuine []byte) []byte // forge builds the copy that arrives first
	}{
		{"corrupted signature", func(t *testing.T, genuine []byte) []byte {
			forged := append([]byte(nil), genuine...)
			types.GetRootAsVertex(forged, 0).SignatureBytes()[0] ^= 0xFF
			return forged
		}},
		{"corrupted body", func(t *testing.T, genuine []byte) []byte {
			forged := append([]byte(nil), genuine...)
			var link types.VertexLink
			if !types.GetRootAsVertex(forged, 0).Parents(&link, 0) {
				t.Fatal("the genuine vertex has no parent to corrupt")
			}
			link.HashBytes()[0] ^= 0xFF
			return forged
		}},
		{"identity of another vertex", func(t *testing.T, genuine []byte) []byte {
			forged := buildTestVertexWithParentLinks(t, newTestValidator(), 1, 0, nil)
			copy(types.GetRootAsVertex(forged, 0).HashBytes(), types.GetRootAsVertex(genuine, 0).HashBytes())
			return forged
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vals, vs := newTestValidatorSet(4)
			dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
			t.Cleanup(func() { dag.Close() })
			setEqualStake(dag, vals, 25)
			ingestRound(t, dag, vals, 0)

			joiner := newTestValidator()
			genuine := buildTestVertexWithParentLinks(t, joiner, 1, 0, storedLinks(dag, 0))

			dag.AddVertex(tc.forge(t, genuine))
			dag.AddVertex(genuine)

			dag.validators.Add(joiner.pubKey, "", [48]byte{})
			dag.processPendingVertices()

			if !dag.store.has(vertexHashOf(genuine)) {
				t.Fatalf("a forged copy sent first made the node lose the genuine vertex")
			}
		})
	}
}

// stormRun is one run of the storm.
type stormRun struct {
	name  string     // name says what sets the run apart
	seed  int64      // seed draws the run
	scale stormScale // scale sizes it
}

// stormRuns are the runs kept, the first ones enough for every attack to work.
var stormRuns = []stormRun{
	{"every attack", 4, stormScale{members: 4, flood: 20, noise: maxPendingShareEntries}},
	{"every attack", 1, stormScale{members: 4, flood: 20, noise: maxPendingShareEntries}},
	{"round wider than a share", 1, stormScale{members: 4, flood: maxPendingShareEntries + 100}},
	{"larger committee", 4, stormScale{members: 7, flood: 20, noise: maxPendingShareEntries}},
}

// TestIngress_StormLeavesOneHonestHistory runs every attack one faulty validator has
// against storage at once, on nodes that see different delivery orders and do not all know
// the same validators. Honest nodes must keep producing, and all end up holding every
// vertex an honest vertex reaches, in its producer's own bytes. Hostile vertices nobody
// honest cites may differ between nodes: nothing needs them, and the test only counts them.
//
// What the nodes decide is not compared: this is about storage alone.
func TestIngress_StormLeavesOneHonestHistory(t *testing.T) {
	runs := stormRuns
	if testing.Short() {
		runs = runs[:2]
	}

	tally := make(map[string]int)
	for _, run := range runs {
		t.Run(fmt.Sprintf("%s, seed %d", run.name, run.seed), func(t *testing.T) {
			s := weather(t, run)
			s.outcomes(tally)
			t.Logf("%d hostile vertices nobody honest cites are stored on some nodes only", s.uncitedApart())
		})
	}

	// Without this, a change that defuses an attack would leave a test that proves nothing.
	for _, effect := range []string{
		signedTwice, withheld, foreign, unknownThere, inventedAsked, copyFirst, shareFilled, spanAsked,
	} {
		if !t.Failed() && tally[effect] == 0 {
			t.Errorf("no run shows that %s", effect)
		}
	}
}

// weather plays a run to its end. It fails if the honest nodes stop producing or end with
// different histories.
func weather(t *testing.T, run stormRun) *ingressStorm {
	t.Helper()

	captureEvents(t) // thousands of events would hide a failure
	s := newIngressStorm(t, run.seed, run.scale)
	s.run()
	s.settle()

	return s
}

// TestIngress_StormReplaysFromItsSeed plays one seed twice. Every node must store the same
// vertices both times, or a failure could not be looked into.
func TestIngress_StormReplaysFromItsSeed(t *testing.T) {
	run := stormRun{seed: 4, scale: stormScale{members: 4, flood: 20}}

	first, second := weather(t, run), weather(t, run)
	if first.tick != second.tick || !slices.Equal(first.fingerprint(), second.fingerprint()) {
		t.Errorf("seed %d gave two different runs, of %d and %d ticks", run.seed, first.tick, second.tick)
	}
}
