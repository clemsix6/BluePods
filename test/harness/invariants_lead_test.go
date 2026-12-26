package harness

import (
	"strings"
	"testing"
)

// nodeLedBy fabricates a node that saw a committee of that size, then the given leaders in
// turn, one round each.
func nodeLedBy(t *testing.T, members int, leaders ...string) *Node {
	t.Helper()

	n := fabricatedNode(t, 0)
	lines := [][]byte{eventLine(t, "epoch.validators.frozen", map[string]any{"epoch": 0, "validators": members})}
	for round, leader := range leaders {
		lines = append(lines, eventLine(t, "consensus.round.advanced", map[string]any{"round": round, "designated": leader}))
	}

	for _, line := range lines {
		if err := n.Journal().Append(line); err != nil {
			t.Fatalf("append: %v", err)
		}
	}

	return n
}

// TestCheckSharedLead asserts that only one validator leading a formed committee for too long
// is flagged.
func TestCheckSharedLead(t *testing.T) {
	sole := strings.Split(strings.Repeat("aa ", soleLeadLimit+1), " ")[:soleLeadLimit+1]
	unknown := strings.Split(strings.Repeat("00 ", soleLeadLimit+1), " ")[:soleLeadLimit+1]
	shared := append(append(append([]string{}, sole[1:]...), "bb"), sole[1:]...)

	cases := []struct {
		name    string   // name is the case's name
		members int      // members is the committee's size
		leaders []string // leaders are those of the successive rounds
		flagged bool     // flagged is whether the check must fail
	}{
		{"one leader for too long", soleLeadCommittee, sole, true},
		{"one leader up to the limit", soleLeadCommittee, sole[1:], false},
		{"another leader in between", soleLeadCommittee, shared, false},
		{"a committee too small to share", soleLeadCommittee - 1, sole, false},
		{"leaders the node does not know", soleLeadCommittee, unknown, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := checkSharedLead(nodeLedBy(t, tc.members, tc.leaders...))
			if (err != nil) != tc.flagged {
				t.Fatalf("checkSharedLead = %v, want flagged %v", err, tc.flagged)
			}
		})
	}
}
