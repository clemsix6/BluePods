package scenarios

import (
	"testing"

	"BluePods/test/harness"
)

// TestScenarioEquivocation lets one validator sign several vertices for the same round, two
// told to different nodes and then hundreds told to all. The honest nodes must commit the
// same history.
func TestScenarioEquivocation(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const flood = 300

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)

	t.Run("tells_the_truth", func(t *testing.T) { requireTrusted(t, c, liar) })

	lie(t, c, liar, "tells_two_stories", func(t *testing.T) {
		round, below := inProgress(liar)
		one, other := liar.Forge(round, below...), liar.Forge(round, below...)

		for i, n := range c.Alive() {
			liar.SendTo(n.Index, []harness.Forged{one, other}[i%2])
		}

		requireJudged(t, c, liar, one)
		requireJudged(t, c, liar, other)
		requireHonestProgress(t, c)
	})

	lie(t, c, liar, "signs_hundreds_in_a_round", func(t *testing.T) {
		round, below := inProgress(liar)

		vertices := make([]harness.Forged, flood)
		for i := range vertices {
			vertices[i] = liar.Forge(round, below...)
		}
		liar.Send(vertices...)

		requireJudged(t, c, liar, vertices[flood-1])
		requireHonestProgress(t, c)
	})

	requireZeroRollback(t, c)
}

// TestScenarioInventedParentFlood fills the honest nodes with vertices that can never be
// stored: each names as many parents as a vertex may, and none of them exists. The whole
// flood is sent once, and the honest nodes must keep the pace they had before it.
func TestScenarioInventedParentFlood(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const (
		flood = 23    // flood is how many such vertices are sent
		ahead = 1_000 // ahead sets their rounds apart from those in progress, so each is recognized in a node's log
	)

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)
	pace := requireTrusted(t, c, liar)

	vertices := make([]harness.Forged, flood)
	for i := range vertices {
		vertices[i] = liar.Forge(liar.Round()+ahead*uint64(i+1), inventedParents(mostParents)...)
	}
	liar.Send(vertices...)

	for _, v := range vertices {
		requireWaiting(t, c, v)
	}

	if flooded := requireHonestProgress(t, c); flooded > pace*3/2 {
		t.Errorf("%d rounds take %v under the flood, %v before it", lyingProgress, flooded, pace)
	}

	requireZeroRollback(t, c)
}
