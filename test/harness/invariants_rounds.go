package harness

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"BluePods/internal/network"
)

const (
	// livenessTimeout bounds how long checkLiveness waits for every alive node
	// to commit past the round teardown found it at.
	livenessTimeout = 30 * time.Second

	// skippedRound is the decision recorded for a round decided with no anchor.
	skippedRound = "skipped"
)

// CheckRollback fails the test if any two nodes, dead or alive, ever decided one
// round differently, or if a node went back on a round. Teardown runs the same
// check; a scenario calls it to prove the property at a precise moment.
func (c *Cluster) CheckRollback(t *testing.T) {
	t.Helper()

	c.report(t, []error{checkRollback(c.Nodes())})
}

// roundDecision is what a node decided for one round.
type roundDecision struct {
	round    uint64 // round is the decided round
	anchor   string // anchor is the committed anchor's hash, or skippedRound
	vertices uint64 // vertices is how many vertices the commit applied (0 for a skip)
	partial  bool   // partial marks a node's first decision after a restart, whose batch a crash may have cut
	node     int    // node is the deciding node's index
}

// checkRollback verifies zero rollback across nodes. A round is decided by
// committing an anchor or by skipping it, and both are final: within each node's
// process-run segment decided rounds strictly increase (a crash may legitimately
// re-decide the last round after restart, but must decide it identically), and
// across all nodes and segments a round decided twice carries the same decision.
// One node committing a round another one skips is a fork, exactly like two
// different anchors. The earliest disputed round is the one reported, since the ones
// after it may only be its consequences. It is a pure function of the nodes'
// journals so it can be unit tested against fabricated ones.
func checkRollback(nodes []*Node) error {
	decided := make(map[uint64]roundDecision)
	disputes := make(map[uint64]error)

	for _, n := range nodes {
		if n == nil {
			continue
		}

		decisions, err := nodeDecisions(n)
		if err != nil {
			return fmt.Errorf("zero rollback:\n%w", err)
		}

		for _, d := range decisions {
			if err := confront(decided, d); err != nil && disputes[d.round] == nil {
				disputes[d.round] = err
			}
		}
	}

	if len(disputes) == 0 {
		return nil
	}

	first := slices.Min(slices.Collect(maps.Keys(disputes)))

	return fmt.Errorf("zero rollback: %d disputed round(s), the earliest being:\n%w", len(disputes), disputes[first])
}

// nodeDecisions lists one node's round decisions in order, failing if they do not
// strictly increase within a segment.
func nodeDecisions(n *Node) ([]roundDecision, error) {
	var out []roundDecision
	lastBySeg := make(map[int]uint64)

	for _, e := range n.Journal().all() {
		d, ok := parseDecision(e)
		if !ok {
			continue
		}

		last, seen := lastBySeg[e.Seg]
		if seen && d.round <= last {
			return nil, fmt.Errorf("node %d segment %d: decided round %d did not strictly increase past %d",
				n.Index, e.Seg, d.round, last)
		}
		lastBySeg[e.Seg] = d.round

		d.node = n.Index
		d.partial = e.Seg > 0 && !seen
		out = append(out, d)
	}

	return out, nil
}

// parseDecision reads the round decision an event carries, ok=false for every
// other event.
func parseDecision(e Event) (d roundDecision, ok bool) {
	switch e.Name {
	case "consensus.anchor.committed":
		d.anchor, ok = e.Attrs["anchor"].(string)
		d.vertices, _ = attrUint64(e.Attrs["vertices"])
	case "consensus.round.skipped":
		d.anchor, ok = skippedRound, true
	}
	if !ok {
		return roundDecision{}, false
	}

	d.round, ok = attrUint64(e.Attrs["round"])

	return d, ok
}

// confront checks a decision against the first one recorded for its round, then
// records it if it is the first. The vertex count matters beside the anchor: two
// nodes that committed the same anchor over different histories apply different
// batches, which betrays an earlier fork even when both name the same anchor. Only
// a decision a crash may have cut short is allowed a smaller batch.
func confront(decided map[uint64]roundDecision, d roundDecision) error {
	first, seen := decided[d.round]
	if !seen || (first.partial && !d.partial) {
		decided[d.round] = d
	}
	if !seen {
		return nil
	}

	if first.anchor != d.anchor {
		return fmt.Errorf("round %d decided two different ways: %s on node %d, %s on node %d",
			d.round, first.anchor, first.node, d.anchor, d.node)
	}

	if first.vertices != d.vertices && !cutShort(first, d) && !cutShort(d, first) {
		return fmt.Errorf("round %d committed the same anchor over different histories: %d vertices on node %d, %d on node %d",
			d.round, first.vertices, first.node, d.vertices, d.node)
	}

	return nil
}

// cutShort reports whether a crash explains d applying fewer vertices than other:
// the vertices applied before the crash are not applied again.
func cutShort(d, other roundDecision) bool {
	return d.partial && d.vertices < other.vertices
}

// attrUint64 converts an event attribute (a JSON-decoded float64) to uint64.
func attrUint64(v any) (uint64, bool) {
	f, ok := toFloat64(v)
	if !ok {
		return 0, false
	}

	return uint64(f), true
}

// checkLiveness verifies that every alive node still commits: from the highest
// round of the sweep, each must commit a later anchor. Convergence cannot see a
// chain that stopped, because nodes frozen at one round agree with each other. A
// cluster left without a supermajority of its nodes is not expected to commit and
// is not checked.
func (c *Cluster) checkLiveness(fps map[int]network.FingerprintResponse) error {
	if len(fps) == 0 || !hasSupermajority(len(c.Alive()), len(c.Nodes())) {
		return nil
	}

	var frontier uint64
	for _, fp := range fps {
		frontier = max(frontier, fp.Round)
	}

	ctx, cancel := context.WithTimeout(context.Background(), livenessTimeout)
	defer cancel()

	if err := c.WaitAll(ctx, "consensus.anchor.committed", AttrGE("round", frontier+1)); err != nil {
		return fmt.Errorf("liveness: no anchor committed past round %d within %v:\n%w", frontier, livenessTimeout, err)
	}

	return nil
}

// hasSupermajority reports whether alive is strictly more than two thirds of total.
func hasSupermajority(alive, total int) bool {
	return 3*alive > 2*total
}
