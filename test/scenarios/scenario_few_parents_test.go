package scenarios

import (
	"testing"

	"BluePods/test/harness"
)

// TestScenarioFewParents gives the cluster a validator whose every vertex names a single
// parent, its own, and cuts one honest node off from the others, which only the liar still
// links to them. Whatever each honest node hears and when, all must decide every round alike.
func TestScenarioFewParents(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const (
		// size is the smallest cluster that withstands one lying validator.
		size = 4

		// apart is the honest node the others stop hearing.
		apart = 2

		// cuts is how many times it is cut off. Who leads a round is drawn from its number:
		// one cut may fall on rounds that show nothing.
		cuts = 4

		// cutRounds is how long a cut lasts. Past anchorSilenceSpanRounds in the consensus
		// package, the others may count the node as gone, which is another matter.
		cutRounds = 12
	)

	c := harness.NewCluster(t, size)
	liar := c.Impersonate(liarIndex)

	t.Run("tells_the_truth", func(t *testing.T) { requireTrusted(t, c, liar) })

	before := highestCommitted(c)
	liar.NameOnlyItself()
	liar.RelayTo(apart)

	lie(t, c, liar, "names_only_itself_while_a_node_is_cut_off", func(t *testing.T) {
		for range cuts {
			c.Partition([]int{0, 1}, []int{apart})
			waitRound(t, liar, liar.Round()+cutRounds)
			c.Heal()

			requireHonestProgress(t, c)
			requireSameCommits(t, c, before)
		}
	})

	requireZeroRollback(t, c)
	t.Fatal("red on purpose, to keep the logs")
}
