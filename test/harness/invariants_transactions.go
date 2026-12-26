package harness

import (
	"fmt"
	"testing"

	"BluePods/internal/events"
)

// entrustedStatus is the status of a transaction that only the holders of its objects
// run. They alone see it fail, so the other nodes rightly publish a success.
const entrustedStatus = "entrusted"

// txInVertex names one appearance of a transaction. Several producers may carry the
// same transaction: its first committed appearance counts, the others are duplicates.
type txInVertex struct {
	tx     string // tx is the transaction's hash
	vertex string // vertex is the hash of the vertex carrying it
}

// nodeVerdict is what a node decided for one appearance of a transaction.
type nodeVerdict struct {
	verdict string // verdict is what protocolVerdict reads from the node's event
	node    int    // node is the deciding node's index
}

// checkSameVerdictsT fails the test if checkSameVerdicts finds two verdicts, and lets the
// checks after it run.
func (c *Cluster) checkSameVerdictsT(t *testing.T) {
	t.Helper()

	if err := checkSameVerdicts(c.Nodes()); err != nil {
		t.Errorf("same verdicts: %v", err)
	}
}

// checkSameVerdicts verifies that all nodes decide each appearance of a transaction
// alike. A node that drops one and accepts the next, or accepts a duplicate again,
// ran the transaction at another place in the order: its state may still end up equal
// to the others', so convergence alone does not show it. It is a pure function of the
// nodes' journals.
func checkSameVerdicts(nodes []*Node) error {
	decided := make(map[txInVertex]nodeVerdict)

	for _, n := range nodes {
		if n == nil {
			continue
		}

		for where, verdict := range firstVerdicts(n) {
			first, seen := decided[where]
			if seen && first.verdict != verdict {
				return fmt.Errorf("%s in vertex %s is %q on node %d and %q on node %d",
					where.tx, where.vertex, first.verdict, first.node, verdict, n.Index)
			}
			decided[where] = nodeVerdict{verdict: verdict, node: n.Index}
		}
	}

	return nil
}

// firstVerdicts returns the first verdict a node gave each appearance of a
// transaction. Later ones are left out: a node that crashed may commit its last round
// again, and finds there the transactions it had already applied.
func firstVerdicts(n *Node) map[txInVertex]string {
	verdicts := make(map[txInVertex]string)

	for _, e := range n.Journal().Events(events.EvTxCommitted) {
		tx, _ := e.Attrs["tx"].(string)
		vertex, _ := e.Attrs["vertex"].(string)
		where := txInVertex{tx: tx, vertex: vertex}

		if _, seen := verdicts[where]; !seen {
			verdicts[where] = protocolVerdict(e)
		}
	}

	return verdicts
}

// protocolVerdict reads the part of a verdict every node must share: the status, and
// the reason too unless only the holders know it. An appearance that leaves nothing to
// remember has no status, so its reason alone counts.
func protocolVerdict(e Event) string {
	status, _ := e.Attrs["status"].(string)
	reason, _ := e.Attrs["reason"].(string)

	switch {
	case status == "":
		return reason
	case status == entrustedStatus || reason == "":
		return status
	default:
		return status + ": " + reason
	}
}
