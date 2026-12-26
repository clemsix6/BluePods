package scenarios

import (
	"testing"
	"time"

	"BluePods/pkg/client"
	"BluePods/test/harness"
)

const (
	// lyingScenarioSize leaves a quorum of honest stake once one validator lies.
	lyingScenarioSize = 5

	// liarIndex is the validator that lies. It is not the bootstrap, so the node every
	// client talks to stays honest.
	liarIndex = 3

	// lyingProgress is how many rounds the honest nodes must commit past an attack.
	lyingProgress = 20

	// lyingBudget is what one attack may cost: the honest nodes commit lyingProgress
	// rounds within it.
	lyingBudget = 30 * time.Second

	// verdictPoll is the period at which a node is asked again what it made of a vertex.
	verdictPoll = 200 * time.Millisecond
)

// TestScenarioLyingValidator replaces one registered validator with an adversary that
// holds its key, and lets it send vertices no honest node would write. Whatever it sends,
// the honest nodes must keep committing within lyingBudget and end in the same state.
//
// Each attack also proves that it reached every honest node, stored or refused: a lie lost
// on the way would pass for one the nodes resisted.
func TestScenarioLyingValidator(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)

	// The adversary must be taken for the validator it replaces, and the cluster must be
	// healthy with it: only then does what follows measure the lies.
	t.Run("tells_the_truth", func(t *testing.T) {
		replaced := c.Node(liarIndex).Journal().Events("consensus.vertex.produced")
		last, _ := replaced[len(replaced)-1].Attrs["round"].(float64)

		requireNoErr(t, c.WaitAll(stepCtx(t), "consensus.vertex.received",
			harness.Attr("producer", hexID(liar.Pubkey())), harness.AttrGE("round", uint64(last)+1)))
		requireHonestProgress(t, c)
	})

	// Every vertex of this chain is well formed. It is an attack by its length alone, and
	// it shows that the ones after it are not judged on the chain that carries them.
	t.Run("releases_a_private_chain", func(t *testing.T) {
		root := liar.Forge(0)
		tied := liar.Graft(root)

		requireJudged(t, c, liar, tied)
		requireHonestProgress(t, c)
	})

	// An honest vertex of round zero has no parent. This one names a vertex that does not
	// exist: a node that stored it would look for it in every history that reaches it.
	t.Run("round_zero_names_an_invented_parent", func(t *testing.T) {
		root := liar.Forge(0, harness.Link{Hash: [32]byte{0xFA, 0xCE}, Producer: liar.Pubkey()})
		liar.Graft(root)

		requireJudged(t, c, liar, root)
		requireHonestProgress(t, c)
	})

	requireZeroRollback(t, c)
}

// requireJudged fails the test unless v reached every honest node, which stored or refused it.
func requireJudged(t *testing.T, c *harness.Cluster, liar *harness.Liar, v harness.Forged) {
	t.Helper()

	waitVerdict(t, c, v, func(n *harness.Node) bool {
		refused := n.Journal().Events("consensus.vertex.rejected", harness.Attr("vertex", hexID(v.Hash)))

		return len(refused) > 0 || liar.Holds(n.Index, v.Hash)
	})
}

// waitVerdict blocks until reached holds on every honest node, failing the test after
// stepTimeout.
func waitVerdict(t *testing.T, c *harness.Cluster, v harness.Forged, reached func(*harness.Node) bool) {
	t.Helper()

	deadline := time.Now().Add(stepTimeout)

	for _, n := range c.Alive() {
		for !reached(n) {
			if time.Now().After(deadline) {
				t.Fatalf("node %d never settled on the forged vertex of round %d", n.Index, v.Round)
			}
			time.Sleep(verdictPoll)
		}
	}
}

// requireHonestProgress fails the test unless every honest node commits lyingProgress more
// rounds within lyingBudget, and a transaction sent now gets the same verdict on all.
func requireHonestProgress(t *testing.T, c *harness.Cluster) {
	t.Helper()

	start := time.Now()
	target := highestCommitted(t, c) + lyingProgress

	for _, n := range c.Alive() {
		for committedRound(n) < target {
			if time.Since(start) > lyingBudget {
				t.Fatalf("node %d committed up to round %d in %v, want %d", n.Index, committedRound(n), lyingBudget, target)
			}
			time.Sleep(eventPollInterval)
		}
	}
	t.Logf("%d rounds committed on every honest node in %v", lyingProgress, time.Since(start).Round(time.Millisecond))

	cli := c.Client(0)
	w, coin := fundedWallet(stepCtx(t), t, cli, c.Node(0), 100_000)
	_, hash, err := w.Split(cli, coin, 1_000, client.NewWallet().Pubkey())
	requireNoErr(t, err)
	requireVerdictAll(stepCtx(t), t, c, hash, true, "")
}

// highestCommitted returns the highest round an honest node has committed.
func highestCommitted(t *testing.T, c *harness.Cluster) uint64 {
	t.Helper()

	var highest uint64
	for _, n := range c.Alive() {
		highest = max(highest, committedRound(n))
	}

	return highest
}

// committedRound returns the round of the last anchor n committed.
func committedRound(n *harness.Node) uint64 {
	committed := n.Journal().Events("consensus.anchor.committed")
	if len(committed) == 0 {
		return 0
	}

	round, _ := committed[len(committed)-1].Attrs["round"].(float64)

	return uint64(round)
}
