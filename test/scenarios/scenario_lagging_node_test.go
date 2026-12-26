package scenarios

import (
	"testing"
	"time"

	"BluePods/test/harness"
)

const (
	// laggingIndex is the node cut from the others until it lags.
	laggingIndex = 4

	// lag is how many rounds the lagging node misses.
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
		missed := cutUntilItLags(t, c, liar)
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

		missed := cutUntilItLags(t, c, liar)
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
			waitHeld(t, liar, laggingIndex, children[i])
		}
	})

	// A third of the peers it can ask take its requests and never answer. Whom it asks is
	// up to chance, so it lags again until it has asked one of them while catching up. What
	// it asks while cut off does not count: nobody else can answer it then.
	lie(t, c, liar, "a_third_of_its_peers_never_answer", func(t *testing.T) {
		const attempts = 8

		asked := c.AddMutePeers(laggingIndex, (lyingScenarioSize-1)/2)

		for range attempts {
			missed := cutUntilItLags(t, c, liar)
			before := asked()
			c.Heal()
			requireCommitted(t, c, missed)
			unanswered := asked() - before
			requireHonestProgress(t, c)

			if unanswered > 0 {
				t.Logf("%d requests were left unanswered while it caught up", unanswered)
				return
			}
		}

		t.Fatalf("the lagging node asked no mute peer while catching up, in %d attempts", attempts)
	})

	requireZeroRollback(t, c)
}

// cutUntilItLags cuts the lagging node from every other for lag rounds, and returns the
// last round it missed. It is still cut then.
//
// The liar is cut from it too: were it to name a vertex that only the lagging node can
// serve, the others would wait for that vertex and build nothing to lag behind.
func cutUntilItLags(t *testing.T, c *harness.Cluster, liar *harness.Liar) uint64 {
	t.Helper()

	var others []int
	for _, n := range c.Nodes() {
		if n.Index != laggingIndex {
			others = append(others, n.Index)
		}
	}

	c.Partition([]int{laggingIndex}, others)
	missed := liar.Round() + lag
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

// waitHeld blocks until node index stores v, failing the test after stepTimeout.
func waitHeld(t *testing.T, liar *harness.Liar, index int, v harness.Forged) {
	t.Helper()

	for deadline := time.Now().Add(stepTimeout); !liar.Holds(index, v.Hash); time.Sleep(verdictPoll) {
		if time.Now().After(deadline) {
			t.Fatalf("node %d never stored the forged vertex of round %d", index, v.Round)
		}
	}
}
