package harness

import (
	"strings"
	"testing"

	"BluePods/internal/events"
)

// producedLine builds a fabricated vertex production event line.
func producedLine(t *testing.T, round uint64, vertex string) []byte {
	t.Helper()

	return eventLine(t, events.EvVertexProduced, map[string]any{"round": round, "vertex": vertex, "txs": 0})
}

// receivedLine builds a fabricated vertex reception event line.
func receivedLine(t *testing.T, round uint64, producer, vertex string) []byte {
	t.Helper()

	return eventLine(t, events.EvVertexReceived, map[string]any{"round": round, "producer": producer, "vertex": vertex})
}

// TestCheckOneVertexPerRound covers what an honest cluster shows and the two ways a
// second vertex surfaces.
func TestCheckOneVertexPerRound(t *testing.T) {
	restarted := nodeWithEvents(t, 0, producedLine(t, 7, "aa"))
	restarted.Journal().NewSegment()
	if err := restarted.Journal().Append(producedLine(t, 7, "bb")); err != nil {
		t.Fatalf("append: %v", err)
	}

	for name, tc := range map[string]struct {
		nodes []*Node         // nodes are the cluster's journals
		liars map[string]bool // liars are the validators a Liar speaks for
		want  string          // want is the expected violation, empty for none
	}{
		"one vertex each, seen by everyone": {nodes: []*Node{
			nodeWithEvents(t, 0, producedLine(t, 7, "aa"), receivedLine(t, 7, "p1", "bb"), producedLine(t, 8, "cc")),
			nodeWithEvents(t, 1, receivedLine(t, 7, "p0", "aa"), producedLine(t, 7, "bb"), receivedLine(t, 7, "p0", "aa")),
			nil,
		}},
		"a node forgot what it had signed": {nodes: []*Node{restarted}, want: "node 0 signed two for round 7"},
		"each peer received a different one": {nodes: []*Node{
			nodeWithEvents(t, 0, receivedLine(t, 7, "p2", "aa")),
			nodeWithEvents(t, 1, receivedLine(t, 7, "p2", "bb")),
		}, want: "p2 signed two for round 7"},
		"a liar signs two on purpose": {nodes: []*Node{
			nodeWithEvents(t, 0, receivedLine(t, 7, "p2", "aa"), receivedLine(t, 7, "p2", "bb")),
		}, liars: map[string]bool{"p2": true}},
		"a liar does not excuse the others": {nodes: []*Node{
			nodeWithEvents(t, 0, receivedLine(t, 7, "p1", "aa"), receivedLine(t, 7, "p1", "bb")),
		}, liars: map[string]bool{"p2": true}, want: "p1 signed two for round 7"},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkOneVertexPerRound(tc.nodes, tc.liars)
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected violation: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want a violation naming %q, got %v", tc.want, err)
			}
		})
	}
}
