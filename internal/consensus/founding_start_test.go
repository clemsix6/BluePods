package consensus

import (
	"testing"
	"time"
)

// startRounds is how many rounds the producers of a start test extend.
const startRounds = 8

// cursorWithProducers founds a chain and lets only some of the founders produce, from
// round 0 on. It returns the commit cursor they reach.
func cursorWithProducers(t *testing.T, founders *ValidatorSet, producers []testValidator) uint64 {
	t.Helper()

	dag := openFounded(t, newTestStorage(t), founders)

	var parents []Hash
	for round := uint64(0); round < startRounds; round++ {
		parents = connectedRound(t, dag, producers, round, parents)
	}
	dag.checkCommits()

	return dag.LastCommittedRound()
}

// TestLoneFounderCommitsFromRound0 runs the real loops of a chain with one founder: it
// is its own quorum, and its first vertex is committed.
func TestLoneFounderCommitsFromRound0(t *testing.T) {
	vals, founders := newTestValidatorSet(1)
	dag := New(newTestStorage(t), founders, &mockBroadcaster{}, testSystemPod, 0, vals[0].privKey, nil)
	t.Cleanup(func() { dag.Close() })

	deadline := time.Now().Add(10 * time.Second)
	for dag.LastCommittedRound() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("cursor at %d: a lone founder does not commit", dag.LastCommittedRound())
		}
		time.Sleep(5 * time.Millisecond)
	}

	first, _ := dag.store.getByRoundProducer(0, vals[0].pubKey)
	if len(first) != 1 {
		t.Fatalf("the founder holds %d vertices of round 0, want 1", len(first))
	}
	if dec := dag.anchorStatus(0); dec.kind != anchorCommit || dec.anchor != first[0] {
		t.Fatalf("round 0 is not committed on the founder's vertex: kind=%d", dec.kind)
	}
}

// TestFoundersNeedAQuorumToStart checks that four equal founders start once three of
// them produce, whichever one is missing, and never with two.
func TestFoundersNeedAQuorumToStart(t *testing.T) {
	vals, founders := newTestValidatorSet(4)

	for missing := range vals {
		if cursor := cursorWithProducers(t, founders, others(vals, vals[missing])); cursor < startRounds/2 {
			t.Errorf("founder %d missing: cursor stops at %d", missing, cursor)
		}
	}

	for i := range vals {
		for j := i + 1; j < len(vals); j++ {
			if cursor := cursorWithProducers(t, founders, []testValidator{vals[i], vals[j]}); cursor != 0 {
				t.Errorf("founders %d and %d alone moved the cursor to %d", i, j, cursor)
			}
		}
	}
}

// TestStartQuorumFollowsTheVotingCap founds a chain on unequal stakes. The two largest
// hold two thirds of the stake and more, yet the cap keeps them under the quorum: they
// need the smallest one.
func TestStartQuorumFollowsTheVotingCap(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	for i, stake := range []uint64{40, 30, 20, 10} {
		founders.SetSelfStake(vals[i].pubKey, stake)
	}

	if cursor := cursorWithProducers(t, founders, vals[:2]); cursor != 0 {
		t.Errorf("the two largest founders alone moved the cursor to %d", cursor)
	}

	withSmallest := []testValidator{vals[0], vals[1], vals[3]}
	if cursor := cursorWithProducers(t, founders, withSmallest); cursor < startRounds/2 {
		t.Errorf("a capped quorum of founders stops at %d", cursor)
	}
}
