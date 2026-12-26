package harness

import (
	"strings"
	"testing"

	"BluePods/internal/network"
)

// anchorLine builds a fabricated consensus.anchor.committed event line, for
// exercising checkRollback without a real node process. It reuses
// journal_test.go's eventLine helper (same package).
func anchorLine(t *testing.T, round uint64, anchor string) []byte {
	t.Helper()

	return eventLine(t, "consensus.anchor.committed", map[string]any{
		"round":    round,
		"anchor":   anchor,
		"producer": "aa",
		"vertices": 1,
	})
}

// skipLine builds a fabricated consensus.round.skipped event line.
func skipLine(t *testing.T, round uint64) []byte {
	t.Helper()

	return eventLine(t, "consensus.round.skipped", map[string]any{"round": round})
}

// nodeWithEvents creates a fabricated node whose journal holds lines, in order.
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

// TestCheckRollbackDetectsNonIncreasingRound asserts a node whose own anchor
// rounds fail to strictly increase within a segment is flagged.
func TestCheckRollbackDetectsNonIncreasingRound(t *testing.T) {
	n := fabricatedNode(t, 0)

	if err := n.Journal().Append(anchorLine(t, 5, "aaaa")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := n.Journal().Append(anchorLine(t, 5, "aaaa")); err != nil {
		t.Fatalf("append: %v", err)
	}

	if err := checkRollback([]*Node{n}); err == nil {
		t.Fatal("expected a rollback violation for a non-increasing round")
	}
}

// TestCheckRollbackDetectsContradiction asserts two nodes recording
// different anchors for the same round are flagged, even though each node's
// own sequence is internally strictly increasing.
func TestCheckRollbackDetectsContradiction(t *testing.T) {
	n0 := fabricatedNode(t, 0)
	n1 := fabricatedNode(t, 1)

	if err := n0.Journal().Append(anchorLine(t, 5, "aaaa")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := n1.Journal().Append(anchorLine(t, 5, "bbbb")); err != nil {
		t.Fatalf("append: %v", err)
	}

	if err := checkRollback([]*Node{n0, n1}); err == nil {
		t.Fatal("expected a rollback violation for a contradicted anchor")
	}
}

// TestCheckRollbackAllowsIdenticalRedecision asserts a round re-decided
// identically (the legitimate post-crash re-decision case) is NOT flagged.
func TestCheckRollbackAllowsIdenticalRedecision(t *testing.T) {
	n0 := fabricatedNode(t, 0)
	n1 := fabricatedNode(t, 1)

	if err := n0.Journal().Append(anchorLine(t, 5, "aaaa")); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := n1.Journal().Append(anchorLine(t, 5, "aaaa")); err != nil {
		t.Fatalf("append: %v", err)
	}

	if err := checkRollback([]*Node{n0, n1}); err != nil {
		t.Fatalf("identical re-decision should not violate rollback: %v", err)
	}
}

// TestCheckRollbackDetectsCommitAgainstSkip asserts that a round one node commits
// and another skips is a contradiction, whichever node is read first.
func TestCheckRollbackDetectsCommitAgainstSkip(t *testing.T) {
	commits := nodeWithEvents(t, 0, anchorLine(t, 5, "aaaa"), anchorLine(t, 6, "bbbb"))
	skips := nodeWithEvents(t, 1, skipLine(t, 5), anchorLine(t, 6, "bbbb"))

	for _, nodes := range [][]*Node{{commits, skips}, {skips, commits}} {
		err := checkRollback(nodes)
		if err == nil || !strings.Contains(err.Error(), "round 5") {
			t.Fatalf("want a contradiction on round 5, got %v", err)
		}
	}
}

// TestCheckRollbackDetectsReversedDecision asserts a single node that skips a
// round it already committed is flagged, within a run and across a restart.
func TestCheckRollbackDetectsReversedDecision(t *testing.T) {
	sameRun := nodeWithEvents(t, 0, anchorLine(t, 5, "aaaa"), skipLine(t, 5))
	if err := checkRollback([]*Node{sameRun}); err == nil {
		t.Fatal("expected a violation for a round committed then skipped in one run")
	}

	restarted := nodeWithEvents(t, 0, anchorLine(t, 5, "aaaa"))
	restarted.Journal().NewSegment()
	if err := restarted.Journal().Append(skipLine(t, 5)); err != nil {
		t.Fatalf("append: %v", err)
	}
	if err := checkRollback([]*Node{restarted}); err == nil {
		t.Fatal("expected a violation for a round committed then skipped after a restart")
	}
}

// TestCheckRollbackAllowsAgreedSkips asserts identical skips, a late joiner's
// truncated history, and an identical re-decision after a restart are accepted.
func TestCheckRollbackAllowsAgreedSkips(t *testing.T) {
	full := nodeWithEvents(t, 0, anchorLine(t, 5, "aaaa"), skipLine(t, 6), anchorLine(t, 7, "cccc"))
	joiner := nodeWithEvents(t, 1, anchorLine(t, 7, "cccc"))

	restarted := nodeWithEvents(t, 2, anchorLine(t, 5, "aaaa"), skipLine(t, 6))
	restarted.Journal().NewSegment()
	for _, line := range [][]byte{skipLine(t, 6), anchorLine(t, 7, "cccc")} {
		if err := restarted.Journal().Append(line); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	if err := checkRollback([]*Node{full, joiner, nil, restarted}); err != nil {
		t.Fatalf("agreed history should not violate rollback: %v", err)
	}
}

// batchLine builds an anchor.committed line for a batch of the given size.
func batchLine(t *testing.T, round uint64, anchor string, vertices int) []byte {
	t.Helper()

	return eventLine(t, "consensus.anchor.committed", map[string]any{
		"round": round, "anchor": anchor, "producer": "aa", "vertices": vertices,
	})
}

// TestCheckRollbackDetectsDifferentBatches asserts two nodes naming the same
// anchor but applying batches of different sizes are flagged: they did not commit
// the same history.
func TestCheckRollbackDetectsDifferentBatches(t *testing.T) {
	n0 := nodeWithEvents(t, 0, batchLine(t, 5, "aaaa", 5))
	n1 := nodeWithEvents(t, 1, batchLine(t, 5, "aaaa", 9))

	if err := checkRollback([]*Node{n0, n1}); err == nil {
		t.Fatal("expected a violation for one anchor committed over two histories")
	}
}

// TestCheckRollbackReportsEarliestDispute asserts the reported round is the first one
// nodes disagreed on, whichever node or order it is met in.
func TestCheckRollbackReportsEarliestDispute(t *testing.T) {
	err := checkRollback([]*Node{
		nodeWithEvents(t, 0, anchorLine(t, 5, "aaaa"), anchorLine(t, 6, "bbbb")),
		nodeWithEvents(t, 1, anchorLine(t, 5, "aaaa"), skipLine(t, 6)),
		nodeWithEvents(t, 2, skipLine(t, 5), anchorLine(t, 6, "bbbb")),
	})

	if err == nil || !strings.Contains(err.Error(), "2 disputed round(s)") || !strings.Contains(err.Error(), "round 5 ") {
		t.Fatalf("got %v, want 2 disputes and round 5", err)
	}
}

// TestCheckRollbackToleratesBatchCutByCrash asserts the first round a node decides
// again after a restart may apply fewer vertices, since the crash can have cut its
// batch, but never more, and that the rounds after it get no such tolerance.
func TestCheckRollbackToleratesBatchCutByCrash(t *testing.T) {
	restartedWith := func(redecided, next int) []*Node {
		peer := nodeWithEvents(t, 0, batchLine(t, 5, "aaaa", 5), batchLine(t, 6, "bbbb", 5))
		crashed := nodeWithEvents(t, 1, batchLine(t, 4, "9999", 5))
		crashed.Journal().NewSegment()
		for _, line := range [][]byte{batchLine(t, 5, "aaaa", redecided), batchLine(t, 6, "bbbb", next)} {
			if err := crashed.Journal().Append(line); err != nil {
				t.Fatalf("append: %v", err)
			}
		}

		return []*Node{crashed, peer}
	}

	if err := checkRollback(restartedWith(2, 5)); err != nil {
		t.Fatalf("batch cut by a crash flagged: %v", err)
	}
	if err := checkRollback(restartedWith(6, 5)); err == nil {
		t.Fatal("expected a violation for a batch that grew across a crash")
	}
	if err := checkRollback(restartedWith(2, 4)); err == nil {
		t.Fatal("expected a violation for a different batch on a round the crash did not touch")
	}
}

// TestCheckLivenessIgnoresClustersThatCannotCommit asserts the check asks nothing
// of a cluster with no sweep, or with too few nodes left to reach a quorum.
func TestCheckLivenessIgnoresClustersThatCannotCommit(t *testing.T) {
	c := &Cluster{nodes: []*Node{fabricatedNode(t, 0)}}

	if err := c.checkLiveness(nil); err != nil {
		t.Fatalf("no sweep: %v", err)
	}
	if err := c.checkLiveness(map[int]network.FingerprintResponse{0: {Round: 4}}); err != nil {
		t.Fatalf("no node alive: %v", err)
	}
}

// TestHasSupermajority pins the boundary: exactly two thirds is not enough.
func TestHasSupermajority(t *testing.T) {
	cases := []struct {
		alive, total int
		want         bool
	}{{1, 1, true}, {4, 5, true}, {3, 5, false}, {4, 6, false}, {5, 6, true}, {8, 10, true}, {6, 10, false}}

	for _, tc := range cases {
		if got := hasSupermajority(tc.alive, tc.total); got != tc.want {
			t.Errorf("hasSupermajority(%d, %d) = %v, want %v", tc.alive, tc.total, got, tc.want)
		}
	}
}
