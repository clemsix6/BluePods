package harness

import (
	"strings"
	"testing"

	"BluePods/internal/events"
)

// verdictLine builds a fabricated transaction verdict event line, a success when
// reason is empty.
func verdictLine(t *testing.T, tx, vertex, reason string) []byte {
	t.Helper()

	return eventLine(t, events.EvTxCommitted, map[string]any{
		"tx": tx, "vertex": vertex, "round": 7, "success": reason == "", "reason": reason,
	})
}

// nodeWithEvents fabricates a node whose journal holds the given event lines.
func nodeWithEvents(t *testing.T, index int, lines ...[]byte) *Node {
	t.Helper()

	n := fabricatedNode(t, index)
	for _, line := range lines {
		if err := n.Journal().Append(line); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	return n
}

// TestCheckSameVerdicts covers what nodes may legitimately publish differently, and
// the two ways a transaction ends up applied at another place in the order.
func TestCheckSameVerdicts(t *testing.T) {
	restarted := nodeWithEvents(t, 0, verdictLine(t, "t1", "aa", ""))
	restarted.Journal().NewSegment()
	if err := restarted.Journal().Append(verdictLine(t, "t1", "aa", "duplicate")); err != nil {
		t.Fatalf("append: %v", err)
	}

	reference := nodeWithEvents(t, 1, verdictLine(t, "t1", "aa", ""), verdictLine(t, "t1", "bb", "duplicate"))

	for name, tc := range map[string]struct {
		nodes []*Node // nodes are the cluster's journals
		want  string  // want is the expected violation, empty for none
	}{
		"the same verdicts, one node joining late": {nodes: []*Node{
			reference, nodeWithEvents(t, 2, verdictLine(t, "t1", "bb", "duplicate")), nil,
		}},
		"only the holders see the pod fail": {nodes: []*Node{
			reference, nodeWithEvents(t, 2, verdictLine(t, "t1", "aa", "execution_error")),
		}},
		"a crashed node commits its last round again": {nodes: []*Node{restarted, reference}},
		"a node missed the first appearance": {nodes: []*Node{
			reference, nodeWithEvents(t, 2, verdictLine(t, "t1", "bb", "")),
		}, want: `t1 in vertex bb is "duplicate" on node 1 and "accepted" on node 2`},
		"a node refuses what another accepts": {nodes: []*Node{
			reference, nodeWithEvents(t, 2, verdictLine(t, "t1", "aa", "version_conflict")),
		}, want: `t1 in vertex aa is "accepted" on node 1 and "version_conflict" on node 2`},
	} {
		t.Run(name, func(t *testing.T) {
			err := checkSameVerdicts(tc.nodes)
			if tc.want == "" && err != nil {
				t.Fatalf("unexpected violation: %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want a violation naming %q, got %v", tc.want, err)
			}
		})
	}
}
