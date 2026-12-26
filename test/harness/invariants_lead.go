package harness

import (
	"fmt"
	"strings"
	"testing"
)

const (
	// soleLeadCommittee is the smallest committee expected to share the lead. In a smaller
	// one the only validator besides the founder may have had no vertex committed yet when
	// the committee was last frozen, and then does not lead by rule.
	soleLeadCommittee = 3

	// soleLeadLimit is how many rounds in a row one validator may lead a committee that keeps
	// its size. One that is being formed waits for its members to have a vertex committed, so
	// the limit stands above what healthy clusters show and below what a cluster that never
	// shares the lead does.
	soleLeadLimit = 75
)

// checkSharedLeadT fails the test if checkSharedLead finds a sole leader. It lets the checks
// after it run: a cluster with one leader can still agree, and that is what hides it.
func (c *Cluster) checkSharedLeadT(t *testing.T) {
	t.Helper()

	for _, n := range c.Nodes() {
		if n == nil {
			continue
		}
		if err := checkSharedLead(n); err != nil {
			t.Errorf("shared lead: %v", err)
			return
		}
	}
}

// checkSharedLead verifies that no validator led more than soleLeadLimit rounds in a row, as n
// announced them, while the committee kept its size. A cluster that depends on one leader
// commits, agrees and converges like any other until that leader fails. It is a pure function
// of the node's journal so it can be unit tested against a fabricated one.
func checkSharedLead(n *Node) error {
	var (
		members uint64
		leader  string
		led     int
	)

	for _, e := range n.Journal().all() {
		switch e.Name {
		case "epoch.validators.frozen":
			if size, ok := attrUint64(e.Attrs["validators"]); ok && size != members {
				members, led = size, 0
			}

		case "consensus.round.advanced":
			designated, _ := e.Attrs["designated"].(string)
			if strings.Trim(designated, "0") == "" {
				continue // the node does not know the committee of that round, so nor its leader
			}
			if designated != leader {
				leader, led = designated, 0
			}

			led++
			if members >= soleLeadCommittee && led > soleLeadLimit {
				return fmt.Errorf("on node %d, validator %s led %d rounds in a row, up to round %v, in a committee of %d",
					n.Index, leader, led, e.Attrs["round"], members)
			}
		}
	}

	return nil
}
