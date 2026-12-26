package scenarios

import (
	"context"
	"slices"
	"testing"
	"time"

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

		first, last := liar.Skip(skipped)
		requireHonestProgress(t, c)
		requireSkipped(t, c, liar, first, last)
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
			first, last := liar.Skip(skipped)
			requireHonestProgress(t, c)
			requireSkipped(t, c, liar, first, last)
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
		from := liar.Round() + 2 // the vertex of the round in progress may already be signed
		requireHonestProgress(t, c)
		requireEveryOther(t, c, liar, from)
		requireZeroRollback(t, c)
	})
}

// requireSkipped fails the test unless every honest node heard nothing from the liar for the
// rounds from first to last, and heard from it again above them.
func requireSkipped(t *testing.T, c *harness.Cluster, liar *harness.Liar, first, last uint64) {
	t.Helper()

	for _, n := range c.Alive() {
		rounds := heardRounds(n, liar)
		if i := slices.IndexFunc(rounds, func(r uint64) bool { return r >= first && r <= last }); i >= 0 {
			t.Fatalf("node %d heard the liar at round %d, which it was to skip", n.Index, rounds[i])
		}
		if !slices.ContainsFunc(rounds, func(r uint64) bool { return r > last }) {
			t.Fatalf("node %d never heard the liar again after round %d", n.Index, last)
		}
	}

	t.Logf("the liar skipped rounds %d to %d", first, last)
}

// requireEveryOther fails the test unless every honest node, from round from on, heard the
// liar several times and never for two rounds in a row.
func requireEveryOther(t *testing.T, c *harness.Cluster, liar *harness.Liar, from uint64) {
	t.Helper()

	for _, n := range c.Alive() {
		rounds := slices.DeleteFunc(heardRounds(n, liar), func(r uint64) bool { return r < from })
		slices.Sort(rounds)

		if len(rounds) < lyingProgress/4 {
			t.Fatalf("node %d heard the liar for %d rounds only from round %d on", n.Index, len(rounds), from)
		}
		for i := 1; i < len(rounds); i++ {
			if rounds[i] == rounds[i-1]+1 {
				t.Fatalf("node %d heard the liar at rounds %d and %d", n.Index, rounds[i-1], rounds[i])
			}
		}
	}
}

// heardRounds returns the rounds n heard a vertex of the liar for, since the liar took the
// validator's place or before.
func heardRounds(n *harness.Node, liar *harness.Liar) []uint64 {
	var rounds []uint64
	for _, e := range n.Journal().Events("consensus.vertex.received", harness.Attr("producer", hexID(liar.Pubkey()))) {
		if round, ok := e.Attrs["round"].(float64); ok {
			rounds = append(rounds, uint64(round))
		}
	}

	return rounds
}

// TestScenarioFrozenNode is the honest side of TestScenarioSkippedRounds: a node hears and
// says nothing for a few seconds, as when its connection drops, then goes on. The others
// must keep committing, and the node must count again: they commit rounds it leads.
func TestScenarioFrozenNode(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	const (
		frozenIndex = 2
		frozenFor   = 4 * time.Second // frozenFor is several rounds, and short of a restart
	)

	c := harness.NewCluster(t, lyingScenarioSize)
	frozen := c.Node(frozenIndex)

	requireHonestProgress(t, c)
	requireLeads(t, c, frozen)

	requireNoErr(t, frozen.Freeze(frozenFor))

	requireHonestProgress(t, c)
	requireLeads(t, c, frozen)
	requireZeroRollback(t, c)
}

// requireLeads fails the test unless every node commits, within lyingBudget, a round that n
// leads and that no node has committed yet.
func requireLeads(t *testing.T, c *harness.Cluster, n *harness.Node) {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), lyingBudget)
	defer cancel()

	next := highestCommitted(c) + 1
	err := c.WaitAll(ctx, "consensus.anchor.committed",
		harness.Attr("producer", hexID(walletFromNodeKey(t, n).Pubkey())), harness.AttrGE("round", next))
	if err != nil {
		t.Fatalf("no round led by node %d is committed past round %d in %v: %v", n.Index, next, lyingBudget, err)
	}
}
