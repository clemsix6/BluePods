package consensus

import "testing"

// An undecided round is resolved through the first later certified anchor. When a
// straggler delivers its backlog with rounds of skew, a node that received it and a node
// that decided first hold different vertices of that round. The tests below build two
// observers that differ only by such a backlog and require the same verdict from both:
// a citation short of the quorum must not change what the certified anchor decides.

// distinctRounds returns a four-validator committee whose rounds 3 and 4
// designate DISTINCT producers, so the queried round's producer and the resolving
// anchor's producer are different nodes. Keys are random, so it retries until the
// deterministic rotation yields two distinct designees.
func distinctRounds(t *testing.T) []testValidator {
	t.Helper()

	for {
		vals, vs := newTestValidatorSet(4)
		dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)
		p3 := designatedProducer(t, dag, vals, 3)
		p4 := designatedProducer(t, dag, vals, 4)
		dag.Close()

		if p3.pubKey != p4.pubKey {
			return vals
		}
	}
}

// newObserverPair builds two observers founded by the same committee.
func newObserverPair(t *testing.T, vals []testValidator) (a, b *DAG) {
	t.Helper()

	build := func() *DAG {
		_, vs := reuseSet(vals)
		dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithDeferredStart())
		t.Cleanup(func() { dag.Close() })
		return dag
	}

	return build(), build()
}

// placer returns a helper that builds a vertex once and inserts it into each of the
// given DAGs, so a shared vertex is byte-identical across observers while a
// backlog-only vertex reaches just the observer that received it.
func placer(t *testing.T) func(dags []*DAG, v testValidator, round uint64, parents []Hash) Hash {
	t.Helper()

	return func(dags []*DAG, v testValidator, round uint64, parents []Hash) Hash {
		data, hash := buildRoundVertex(t, v, round, parents)
		for _, d := range dags {
			d.store.add(data, hash, round, v.pubKey)
		}
		return hash
	}
}

// memberExcept returns the first validator that is neither of the two excluded ones.
func memberExcept(vals []testValidator, a, b testValidator) testValidator {
	for _, v := range vals {
		if v.pubKey != a.pubKey && v.pubKey != b.pubKey {
			return v
		}
	}

	panic("no validator outside the two excluded")
}

// buildLateBacklog builds two observers that differ only by the straggler's backlog. Round
// 3's designated vertex, or only its lone round-4 citer when both hold the vertex, reaches
// `received` and not `waiting`. Round 4's certified anchor, on both, omits the vertex.
func buildLateBacklog(t *testing.T, vals []testValidator, bothHoldVertex bool) (received, waiting *DAG) {
	t.Helper()

	received, waiting = newObserverPair(t, vals)

	queried := designatedProducer(t, received, vals, 3)
	resolving := designatedProducer(t, received, vals, 4)

	place := placer(t)
	both := []*DAG{received, waiting}
	backlog := []*DAG{received}

	holders := backlog
	if bothHoldVertex {
		holders = both
	}

	vertex := place(holders, queried, 3, nil)
	place(backlog, memberExcept(vals, queried, resolving), 4, []Hash{vertex})

	// Round 5 certifies the round-4 anchor, which omits the round-3 vertex.
	anchor := place(both, resolving, 4, nil)
	for _, c := range others(vals, resolving) {
		place(both, c, 5, []Hash{anchor})
	}

	return received, waiting
}

// TestLateBacklogDoesNotForkTheResolution checks that a straggler's backlog leaves the
// verdict of an undecided round unchanged, whether the node that lacks it misses the
// designated vertex itself or only a citation of it.
func TestLateBacklogDoesNotForkTheResolution(t *testing.T) {
	const round = 3

	for name, bothHoldVertex := range map[string]bool{"vertex_missing": false, "citation_missing": true} {
		t.Run(name, func(t *testing.T) {
			received, waiting := buildLateBacklog(t, distinctRounds(t), bothHoldVertex)

			decReceived := received.anchorStatus(round)
			decWaiting := waiting.anchorStatus(round)

			if decReceived != decWaiting {
				t.Fatalf("a late backlog forked round %d: received=%+v waiting=%+v", round, decReceived, decWaiting)
			}
			if decWaiting.kind != anchorSkip {
				t.Fatalf("the certified anchor omits the vertex, so the round is skipped, got kind=%d", decWaiting.kind)
			}
		})
	}
}
