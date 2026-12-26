package scenarios

import (
	"testing"

	"BluePods/test/harness"
)

// TestScenarioSkippedRounds lets one validator stay silent for a few rounds, then take part
// again without ever signing them. It votes on a round and withholds the next vote, which
// the others may wait for: they must decide those rounds without it.
func TestScenarioSkippedRounds(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const skipped = 4 // skipped is short of the absence after which nodes stop expecting a vote

	// The committee has just come under the strict commit rule, and a node may still build
	// its rounds without waiting for the others.
	t.Run("as_the_strict_rule_begins", func(t *testing.T) {
		c := harness.NewCluster(t, lyingScenarioSize)
		liar := c.Impersonate(liarIndex)

		liar.Skip(skipped)
		requireHonestProgress(t, c)
		requireZeroRollback(t, c)
	})

	// Whether a vote is missed depends on who was ahead when the silence began, so the liar
	// tries several times.
	t.Run("in_a_settled_cluster", func(t *testing.T) {
		const attempts = 8

		c := harness.NewCluster(t, lyingScenarioSize)
		liar := c.Impersonate(liarIndex)
		requireTrusted(t, c, liar)

		for range attempts {
			liar.Skip(skipped)
			requireHonestProgress(t, c)
		}
		requireZeroRollback(t, c)
	})

	// Half of its votes are missing for as long as it wishes, and it is never absent long
	// enough to be counted out.
	t.Run("every_other_round", func(t *testing.T) {
		c := harness.NewCluster(t, lyingScenarioSize)
		liar := c.Impersonate(liarIndex)
		requireTrusted(t, c, liar)

		liar.SkipAfterEach(1)
		requireHonestProgress(t, c)
		requireZeroRollback(t, c)
	})
}
