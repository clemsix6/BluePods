package scenarios

import (
	"testing"
	"time"

	"BluePods/test/harness"
)

const (
	// laggingIndex is the node cut from the others until it lags.
	laggingIndex = 4

	// lag is how many rounds the lagging node misses, unless a step says otherwise.
	lag = 30
)

// TestScenarioLaggingNode cuts one node from the others until it lags, then lets it catch
// up while someone gets in its way. It must commit every round it missed within the same
// budget as with nobody in its way.
func TestScenarioLaggingNode(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)
	requireTrusted(t, c, liar)

	lie(t, c, liar, "nobody_in_its_way", func(t *testing.T) {
		missed := cutUntilItLags(t, c, liar, lag)
		c.Heal()
		requireCommitted(t, c, missed)
		requireHonestProgress(t, c)
	})

	// These vertices wait on the lagging node alone, while it stores the ones it missed.
	lie(t, c, liar, "large_vertices_that_wait", func(t *testing.T) {
		const (
			count = 3       // count is how many are sent
			size  = 2 << 20 // size is the filler of each
		)

		missed := cutUntilItLags(t, c, liar, lag)
		c.Heal()

		var parents, children [count]harness.Forged
		for i := range count {
			parents[i], children[i] = withholdParent(liar, size)
			liar.SendTo(laggingIndex, children[i])
		}

		requireCommitted(t, c, missed)
		requireHonestProgress(t, c)

		// Storing them once their parents come proves that they were there all along.
		for i := range count {
			liar.Send(parents[i])
			_, err := c.Node(laggingIndex).WaitEvent(stepCtx(t), "consensus.vertex.received",
				harness.Attr("vertex", hexID(children[i].Hash)))
			requireNoErr(t, err)
		}
	})

	// A validator that votes like the others, but answers no request: nothing tells the
	// lagging node to ask another. Whom it asks first is up to chance, so it lags again, for
	// just long enough to ask for a range, until it has asked the mute one.
	lie(t, c, liar, "a_validator_never_answers_it", func(t *testing.T) {
		const (
			attempts = 24 // attempts leaves one chance in a thousand never to ask it
			shortLag = 15 // shortLag is more rounds than a node fetches one vertex at a time
		)

		asked := liar.GoMute(laggingIndex)

		for range attempts {
			missed := cutUntilItLags(t, c, liar, shortLag)
			c.Heal()
			requireCommitted(t, c, missed)

			if asked() > 0 {
				requireHonestProgress(t, c)
				return
			}
		}

		t.Fatalf("the lagging node never asked the mute validator, in %d attempts", attempts)
	})

	requireZeroRollback(t, c)
}

// cutUntilItLags cuts the lagging node from every other for that many rounds, and returns the
// last round it missed. It is still cut then.
//
// The liar is cut from it too: were it to name a vertex that only the lagging node can
// serve, the others would wait for that vertex and build nothing to lag behind.
func cutUntilItLags(t *testing.T, c *harness.Cluster, liar *harness.Liar, rounds uint64) uint64 {
	t.Helper()

	var others []int
	for _, n := range c.Nodes() {
		if n.Index != laggingIndex {
			others = append(others, n.Index)
		}
	}

	c.Partition([]int{laggingIndex}, others)
	missed := liar.Round() + rounds
	waitRound(t, liar, missed)

	return missed
}

// waitRound blocks until the honest nodes build round, failing the test after stepTimeout.
func waitRound(t *testing.T, liar *harness.Liar, round uint64) {
	t.Helper()

	for deadline := time.Now().Add(stepTimeout); liar.Round() < round; time.Sleep(eventPollInterval) {
		if time.Now().After(deadline) {
			t.Fatalf("the honest nodes are at round %d after %v, want %d", liar.Round(), stepTimeout, round)
		}
	}
}
