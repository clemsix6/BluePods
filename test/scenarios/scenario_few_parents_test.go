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

		// mostCuts is how many times it may be cut off before the liar led when it matters.
		mostCuts = 10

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
		for led := (ledAbove{}); !led.next || !led.second; {
			if led.cuts == mostCuts {
				t.Fatalf("the liar never led both one and two rounds above an honest node in %d cuts: nothing was tried", mostCuts)
			}

			first := liar.Round()
			c.Partition([]int{0, 1}, []int{apart})
			waitRound(t, liar, first+cutRounds)
			c.Heal()

			requireHonestProgress(t, c)
			requireSameCommits(t, c, before)
			led.count(t, []*harness.Node{c.Node(0), c.Node(1)}, liar, first, first+cutRounds)
		}
	})

	requireZeroRollback(t, c)
}

// ledAbove tells which rounds the liar led while a node was cut off. The scenario tries
// something only where the liar leads just above a node the others still hear, and who leads
// a round is drawn from its number: without this, it could pass having tried nothing.
type ledAbove struct {
	cuts   int  // cuts is how many cuts were looked at
	next   bool // next reports whether it led a round right above such a round
	second bool // second reports whether it led a round two above such a round
}

// count looks at who led the rounds of one cut, from first to last. The nodes of heard are
// the ones still heard.
func (l *ledAbove) count(t *testing.T, heard []*harness.Node, liar *harness.Liar, first, last uint64) {
	t.Helper()

	l.cuts++

	leaders := make(map[uint64]any)
	for _, e := range heard[0].Journal().Events("consensus.round.advanced", harness.AttrGE("round", first)) {
		round, _ := e.Attrs["round"].(float64)
		leaders[uint64(round)] = e.Attrs["designated"]
	}

	lies := hexID(liar.Pubkey())
	for round := first; round+2 <= last; round++ {
		for _, n := range heard {
			if leaders[round] != hexID(walletFromNodeKey(t, n).Pubkey()) {
				continue
			}
			l.next = l.next || leaders[round+1] == lies
			l.second = l.second || leaders[round+2] == lies
		}
	}
}
