package consensus

import "testing"

// deadPairWedge is the first of two consecutive rounds whose designated producers
// crashed; the commit cursor must eventually pass both to reach the certified anchor.
const deadPairWedge = 2

// TestCommitWedge_DeadPairReachesCertifiedAnchor covers two consecutive anchor rounds
// each designated to a validator that crashed and produced nothing. Both are directly
// blamed (a next-round quorum cites none of the absent producer), so the cursor must
// skip each and reach the live certified anchor beyond them instead of freezing while
// production races on.
func TestCommitWedge_DeadPairReachesCertifiedAnchor(t *testing.T) {
	dag := buildDeadPairWedge(t, distinctDesignationVals(t))

	dag.checkCommits()

	if got := dag.LastCommittedRound(); got < deadPairWedge+3 {
		t.Fatalf("both dead rounds must be skipped and the certified anchor committed: cursor=%d, want at least %d", got, deadPairWedge+3)
	}
}

// distinctDesignationVals generates a ten-validator committee whose rounds 2, 3 and 4
// designate three DISTINCT producers, so the two crashed producers of the wedge rounds
// and the live certifier of round 4 are different nodes. Keys are random, so it retries
// until the deterministic rotation yields three distinct designees.
func distinctDesignationVals(t *testing.T) []testValidator {
	t.Helper()

	for {
		vals, vs := newTestValidatorSet(10)
		dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)

		p2 := designatedProducer(t, dag, vals, 2)
		p3 := designatedProducer(t, dag, vals, 3)
		p4 := designatedProducer(t, dag, vals, 4)
		dag.Close()

		if p2.pubKey != p3.pubKey && p2.pubKey != p4.pubKey && p3.pubKey != p4.pubKey {
			return vals
		}
	}
}

// buildDeadPairWedge builds the dead-pair wedge fixture. Rounds 0-1 commit cleanly with
// the whole committee; then the designated producers of rounds 2 and 3 crash — they
// produce nothing from round 2 on — while the other eight extend a fully connected DAG
// through round 25. Round 4's anchor is certified by the survivors, and the chain runs
// past the silence horizon so both crashed producers are provably span-silent above
// their frontiers.
func buildDeadPairWedge(t *testing.T, vals []testValidator) *DAG {
	t.Helper()

	_, vs := reuseSet(vals)

	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)
	t.Cleanup(func() { dag.Close() })

	disableTxAuth(dag)
	dag.round.Store(30) // production races ahead of the frozen commit cursor

	p2 := designatedProducer(t, dag, vals, 2)
	p3 := designatedProducer(t, dag, vals, 3)

	survivors := make([]testValidator, 0, len(vals)-2)
	for _, v := range vals {
		if v.pubKey != p2.pubKey && v.pubKey != p3.pubKey {
			survivors = append(survivors, v)
		}
	}

	// Rounds 0-1: the whole committee produces, so each round commits cleanly and the
	// cursor reaches the first wedge round.
	r0 := connectedRound(t, dag, vals, 0, nil)
	prev := connectedRound(t, dag, vals, 1, r0)

	// Rounds 2-25: only the survivors produce. p2 and p3 are absent from every round of
	// the silence span above both frontiers, so their rounds are dead (no designated
	// vertex, directly blamed), while round 4's designated survivor anchors a certified
	// chain the store carries past the silence horizon.
	for r := uint64(2); r <= 25; r++ {
		prev = connectedRound(t, dag, survivors, r, prev)
	}

	assertDeadPairFixture(t, dag)

	return dag
}

// assertDeadPairFixture guards the wedge test against a broken fixture: both wedge rounds
// must be blamed, and round 4 must host the certified anchor the cursor has to reach.
func assertDeadPairFixture(t *testing.T, dag *DAG) {
	t.Helper()

	for _, r := range []uint64{deadPairWedge, deadPairWedge + 1} {
		if verdict, _ := dag.directAnchorVerdict(r); verdict != verdictBlamed {
			t.Fatalf("setup: dead round %d verdict=%d, want %d", r, verdict, verdictBlamed)
		}
	}

	if dec := dag.anchorStatus(deadPairWedge + 2); dec.kind != anchorCommit {
		t.Fatalf("setup: round %d must host a certified anchor, got kind=%d", deadPairWedge+2, dec.kind)
	}
}
