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

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)

	t.Run("tells_the_truth", func(t *testing.T) { requireTrusted(t, c, liar) })

	// The round must be one the liar leads: the nodes then have to agree on which story, if
	// any, they commit.
	lie(t, c, liar, "tells_two_stories_of_a_round_it_leads", func(t *testing.T) {
		before := highestCommitted(c)

		for _, story := range twoStories(t, c, liar) {
			requireStored(t, c, liar, story)
		}

		requireHonestProgress(t, c)
		requireSameCommits(t, c, before)
	})

	lie(t, c, liar, "signs_hundreds_in_a_round", func(t *testing.T) {
		const flood = 300

		before := highestCommitted(c)
		round, below := inProgress(liar)
		for _, parent := range below {
			requireStored(t, c, liar, harness.Forged{Link: parent, Round: round - 1})
		}

		vertices := make([]harness.Forged, flood)
		for i := range vertices {
			vertices[i] = liar.Forge(round, below...)
		}
		liar.Send(vertices...)

		// Their round also holds the vertex every node expects from this validator.
		waitVerdict(t, c, vertices[0], func(n *harness.Node) bool {
			return len(n.Journal().Events("consensus.vertex.received",
				harness.Attr("producer", hexID(liar.Pubkey())), harness.Attr("round", round))) > flood
		})
		requireHonestProgress(t, c)
		requireSameCommits(t, c, before)
	})

	requireZeroRollback(t, c)
}

// twoStories returns two vertices the liar signed for one round it leads, each told to half of
// the honest nodes. Who leads a round is drawn from its number, so the liar tells two stories
// of one round after another until it leads one.
func twoStories(t *testing.T, c *harness.Cluster, liar *harness.Liar) [2]harness.Forged {
	t.Helper()

	const attempts = 60

	for range attempts {
		stories := liar.TellTwoStories()

		advanced, err := c.Node(0).WaitEvent(stepCtx(t), "consensus.round.advanced", harness.Attr("round", stories[0].Round))
		requireNoErr(t, err)

		if advanced.Attrs["designated"] == hexID(liar.Pubkey()) {
			t.Logf("the liar told two stories of round %d, which it leads", stories[0].Round)
			return stories
		}
	}

	t.Fatalf("the liar led none of %d rounds", attempts)

	return [2]harness.Forged{}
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
