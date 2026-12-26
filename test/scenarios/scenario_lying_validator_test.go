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
// Each attack also proves that it reached every honest node, stored or refused: a lie lost
// on the way would pass for one the nodes resisted.
func TestScenarioLyingValidator(t *testing.T) {
	if testing.Short() {
		t.Skip("scenario")
	}

	c := harness.NewCluster(t, lyingScenarioSize)
	liar := c.Impersonate(liarIndex)

	t.Run("tells_the_truth", func(t *testing.T) { requireTrusted(t, c, liar) })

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

	// The parent exists, but only the liar has it. A node cannot tell it from an invented
	// one: it must wait without storing the child, and store it once the parent comes.
	t.Run("names_a_parent_it_withholds", func(t *testing.T) {
		withheld, child := withholdParent(liar, 0)
		liar.Send(child)
		requireHonestProgress(t, c)
		requireNotStored(t, c, liar, child)

		liar.Send(withheld)
		requireStored(t, c, liar, child)
	})

	// Every mention of a parent costs a check, and this parent is heavy.
	t.Run("names_a_heavy_parent_thousands_of_times", func(t *testing.T) {
		round, below := inProgress(liar)
		heavy := liar.ForgeHeavy(round, 2<<20, below...)
		liar.Send(heavy)
		requireJudged(t, c, liar, heavy)

		v := liar.Forge(round+1, slices.Repeat([]harness.Link{heavy.Link}, mostParents)...)
		liar.Send(v)
		requireRefused(t, c, v)
		requireHonestProgress(t, c)
	})

	// A node that stored it could never serve it to one that missed it.
	t.Run("signs_a_vertex_too_large_to_serve", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.ForgeHeavy(round, largestVertex, below...)
		liar.Send(v)
		requireRefused(t, c, v)
		requireHonestProgress(t, c)
	})

	// The rest of the cluster learns of it from that node alone.
	t.Run("sends_a_large_vertex_to_one_node", func(t *testing.T) {
		round, below := inProgress(liar)
		v := liar.ForgeHeavy(round, largestVertex-largestVertex/8, below...)
		liar.SendTo(0, v)
		requireStored(t, c, liar, v)
		requireHonestProgress(t, c)
	})

	t.Run("lies_about_who_signed_a_parent", func(t *testing.T) {
		round, below := inProgress(liar)
		other := slices.IndexFunc(below, func(l harness.Link) bool { return l.Producer != liar.Pubkey() })
		v := liar.Forge(round, harness.Link{Hash: below[other].Hash, Producer: liar.Pubkey()})
		liar.Send(v)
		requireJudged(t, c, liar, v)
		requireHonestProgress(t, c)
	})

	t.Run("names_a_parent_of_another_round", func(t *testing.T) {
		round, stored := inProgress(liar)
		requireStored(t, c, liar, harness.Forged{Link: stored[0], Round: round - 1})

		v := liar.Forge(round+1, stored[0])
		liar.Send(v)
		requireRefused(t, c, v)
		requireHonestProgress(t, c)
	})

	// A node measures how late it is by the rounds it hears of.
	t.Run("claims_a_round_far_ahead", func(t *testing.T) {
		v := liar.Forge(liar.Round()+1_000_000, inventedParents(1)...)
		liar.Send(v)
		requireWaiting(t, c, v)
		requireHonestProgress(t, c)
	})

	// A lie that had silenced the liar would have left the ones after it unheard.
	t.Run("is_still_heard", func(t *testing.T) { requireTrusted(t, c, liar) })

	requireZeroRollback(t, c)
}
