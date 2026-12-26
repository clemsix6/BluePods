package scenarios

import (
	"slices"
	"testing"

	"BluePods/test/harness"
)

// TestScenarioLyingValidator replaces one registered validator with an adversary that
// holds its key, and lets it send vertices no honest node would write. Whatever it sends,
// the honest nodes must keep committing within lyingBudget and end in the same state.
//
// Each attack also proves what every honest node made of it, stored, set aside or refused for
// the reason it should be: a lie lost on the way would pass for one the nodes resisted.
func TestScenarioLyingValidator(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)

	t.Run("tells_the_truth", func(t *testing.T) { requireTrusted(t, c, liar) })

	// Every vertex of this chain is well formed. It is an attack by its length alone, and
	// it shows that the ones after it are not judged on the chain that carries them. One
	// commit applies it whole, from round zero on, which every node here has the history for.
	lie(t, c, liar, "releases_a_private_chain", func(t *testing.T) {
		before := highestCommitted(c)
		tied := liar.Graft(liar.Forge(0))

		requireStored(t, c, liar, tied)
		requireHonestProgress(t, c)

		if most := requireSameCommits(t, c, before); most < tied.Round {
			t.Fatalf("no commit applied the private chain: %d vertices at most, the chain has %d", most, tied.Round)
		}
	})

	// An honest vertex of round zero has no parent. This one names a vertex that does not
	// exist: a node that stored it would look for it in every history that reaches it.
	lie(t, c, liar, "round_zero_names_an_invented_parent", func(t *testing.T) {
		root := liar.Forge(0, harness.Link{Hash: [32]byte{0xFA, 0xCE}, Producer: liar.Pubkey()})
		liar.Graft(root)

		requireRefused(t, c, root, "parent_round")
		requireHonestProgress(t, c)
	})

	// The parent exists, but only the liar has it. A node cannot tell it from an invented
	// one: it must wait without storing the child, and store it once the parent comes.
	lie(t, c, liar, "names_a_parent_it_withholds", func(t *testing.T) {
		withheld, child := withholdParent(liar, 0)
		liar.Send(child)
		requireHonestProgress(t, c)
		requireNotStored(t, c, liar, child)

		liar.Send(withheld)
		requireStored(t, c, liar, child)
	})

	// Every mention of a parent costs a check.
	lie(t, c, liar, "names_one_parent_thousands_of_times", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.Forge(round, slices.Repeat(below[:1], mostParents)...)
		liar.Send(v)
		requireRefused(t, c, v, "repeated_parent")
		requireHonestProgress(t, c)
	})

	// A node that stored it could never serve it to one that missed it.
	lie(t, c, liar, "signs_a_vertex_too_large_to_serve", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.ForgeHeavy(round, largestVertex, below...)
		liar.Send(v)
		requireRefused(t, c, v, "too_large")
		requireHonestProgress(t, c)
	})

	// The rest of the cluster learns of it from that node alone.
	lie(t, c, liar, "sends_a_large_vertex_to_one_node", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.ForgeHeavy(round, largestVertex-largestVertex/8, below...)
		liar.SendTo(0, v)
		requireStored(t, c, liar, v)
		requireHonestProgress(t, c)
	})

	// A node looks a parent up by its hash alone, so this lie changes nothing: the vertex is
	// stored like any other.
	lie(t, c, liar, "lies_about_who_signed_a_parent", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.Forge(round, harness.Link{Hash: below[0].Hash, Producer: liar.Pubkey()})
		liar.Send(v)
		requireStored(t, c, liar, v)
		requireHonestProgress(t, c)
	})

	lie(t, c, liar, "names_a_parent_of_another_round", func(t *testing.T) {
		round, stored := inProgress(liar)
		requireStored(t, c, liar, harness.Forged{Link: stored[0], Round: round - 1})

		v := liar.Forge(round+1, stored[0])
		liar.Send(v)
		requireRefused(t, c, v, "parent_round")
		requireHonestProgress(t, c)
	})

	// A node measures how late it is by the rounds it hears of.
	lie(t, c, liar, "claims_a_round_far_ahead", func(t *testing.T) {
		v := liar.Forge(liar.Round()+1_000_000, inventedParents(1)...)
		liar.Send(v)
		requireWaiting(t, c, v)
		requireHonestProgress(t, c)
	})

	// A lie that had silenced the liar would have left the ones after it unheard.
	t.Run("is_still_heard", func(t *testing.T) { requireTrusted(t, c, liar) })

	requireZeroRollback(t, c)
}
