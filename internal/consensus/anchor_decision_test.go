package consensus

import (
	"slices"
	"testing"
)

// setEqualStake gives every validator the same self-stake, so a 2/3 capped-stake
// quorum is a clean three-of-four majority under the default voting cap.
func setEqualStake(dag *DAG, vals []testValidator, stake uint64) {
	for _, v := range vals {
		dag.validators.SetSelfStake(v.pubKey, stake)
	}

	// Freeze the epoch-0 genesis committee now that stakes are final, so the anchor
	// path resolves epoch 0 from the frozen snapshot rather than the (removed) live-set
	// fallback.
	freezeGenesis(dag)
}

// addDagVertex builds a signed vertex for v at round with the given parents and
// inserts it directly into the DAG store, returning its hash.
func addDagVertex(t *testing.T, dag *DAG, v testValidator, round uint64, parents []Hash) Hash {
	t.Helper()

	data, hash := buildRoundVertex(t, v, round, parents)
	dag.store.add(data, hash, round, v.pubKey)

	return hash
}

// designatedProducer returns the validator designated as the anchor producer for
// the round, failing if the designation does not resolve to a known test validator.
func designatedProducer(t *testing.T, dag *DAG, vals []testValidator, round uint64) testValidator {
	t.Helper()

	pk, ok := dag.anchorProducerFor(round)
	if !ok {
		t.Fatalf("round %d: no anchor producer designated", round)
	}

	for _, v := range vals {
		if v.pubKey == pk {
			return v
		}
	}

	t.Fatalf("round %d: designated producer not among test validators", round)
	return testValidator{}
}

// others returns the validators other than the given one, preserving order.
func others(vals []testValidator, except testValidator) []testValidator {
	var out []testValidator
	for _, v := range vals {
		if v.pubKey != except.pubKey {
			out = append(out, v)
		}
	}

	return out
}

// newDecisionDAG builds a four-validator DAG with equal stake, the standard fixture
// for the anchor decision tests (quorum = three of four).
func newDecisionDAG(t *testing.T) ([]testValidator, *DAG) {
	t.Helper()

	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil)
	t.Cleanup(func() { dag.Close() })
	setEqualStake(dag, vals, 25)

	return vals, dag
}

// TestAnchorStatusDirectCertify verifies that a designated producer's single
// vertex, cited by a round-N+1 stake quorum among its direct parents, is certified
// and committed as the round's anchor.
func TestAnchorStatusDirectCertify(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	v := addDagVertex(t, dag, producer, round, nil)

	// Three of four validators cite v at round+1 → certification quorum.
	for _, c := range others(vals, producer)[:3] {
		addDagVertex(t, dag, c, round+1, []Hash{v})
	}

	dec := dag.anchorStatus(round)
	if dec.kind != anchorCommit || dec.anchor != v {
		t.Fatalf("expected commit(%x), got kind=%d anchor=%x", v[:4], dec.kind, dec.anchor[:4])
	}
}

// TestAnchorStatusDirectBlame verifies that a round-N+1 stake quorum citing no
// vertex of the designated producer blames the round, which is skipped, even
// though the producer did produce a vertex.
func TestAnchorStatusDirectBlame(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	addDagVertex(t, dag, producer, round, nil) // present but ignored by the quorum

	// Three of four validators cite nothing of the producer at round+1 → blame quorum.
	for _, c := range others(vals, producer)[:3] {
		addDagVertex(t, dag, c, round+1, nil)
	}

	if dec := dag.anchorStatus(round); dec.kind != anchorSkip {
		t.Fatalf("expected skip, got kind=%d", dec.kind)
	}
}

// TestAnchorStatusLoneSupporterDoesNotCertify verifies that a single small-stake
// supporter cannot certify, and that certification reads round-N+1 DIRECT parents
// only: a round-N+2 vertex transitively reaching the anchor must not count as
// support. With no later direct verdict the round is WAIT.
func TestAnchorStatusLoneSupporterDoesNotCertify(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	v := addDagVertex(t, dag, producer, round, nil)

	other := others(vals, producer)
	// Only ONE round-N+1 vertex cites v (25% stake, below the 2/3 quorum).
	supporter := addDagVertex(t, dag, other[0], round+1, []Hash{v})

	// A round-N+2 vertex transitively reaches v through the lone supporter. The rule
	// must read round-N+1 direct parents only, so this must not manufacture support.
	addDagVertex(t, dag, other[1], round+2, []Hash{supporter})

	verdict, _ := dag.directAnchorVerdict(round)
	if verdict == verdictCertified {
		t.Fatal("a lone 25% supporter must not certify; round+2 reachability must not count")
	}
	if verdict == verdictBlamed {
		t.Fatal("a present supporter means the round is not blamed")
	}

	if dec := dag.anchorStatus(round); dec.kind != anchorWait {
		t.Fatalf("expected wait with no later verdict, got kind=%d", dec.kind)
	}
}

// TestAnchorStatusC1ForkRegression is the anti-fork regression from the reverted
// first attempt: the designated producer equivocates E1/E2 and the round-N+1
// quorum cites E2. A node holding only E2 and a node holding E1+E2 must BOTH
// certify E2 — the quorum selects the anchor, never a local view. More evidence
// (adding E1 to the E2-only node) must never flip the formed verdict.
func TestAnchorStatusC1ForkRegression(t *testing.T) {
	vals := make([]testValidator, 4)
	pubkeys := make([]Hash, 4)
	for i := range vals {
		vals[i] = newTestValidator()
		pubkeys[i] = vals[i].pubKey
	}

	build := func() *DAG {
		dag := New(newTestStorage(t), NewValidatorSet(pubkeys), nil, testSystemPod, 0, vals[0].privKey, nil)
		t.Cleanup(func() { dag.Close() })
		setEqualStake(dag, vals, 25)
		return dag
	}

	const round = 3

	// Both instances share membership, so both designate the same producer.
	ref := build()
	producer := designatedProducer(t, ref, vals, round)

	// The producer equivocates: distinct parents give E1 and E2 distinct hashes.
	e1Data, e1 := buildRoundVertex(t, producer, round, []Hash{{0x01}})
	e2Data, e2 := buildRoundVertex(t, producer, round, []Hash{{0x02}})

	other := others(vals, producer) // three validators form the E2 quorum

	// Build the E2-citing quorum once so both instances ingest identical bytes.
	type built struct {
		data     []byte
		hash     Hash
		producer Hash
	}
	var quorum []built
	for _, c := range other[:3] {
		d, h := buildRoundVertex(t, c, round+1, []Hash{e2})
		quorum = append(quorum, built{d, h, c.pubKey})
	}
	// One round-N+1 vertex from the producer citing its own E1 (only the E1+E2 node
	// holds it); a lone 25% supporter of E1 that must not defeat the E2 quorum.
	e1CiteData, e1Cite := buildRoundVertex(t, producer, round+1, []Hash{e1})

	// Node X holds ONLY E2 plus the E2-citing quorum.
	dagX := build()
	dagX.store.add(e2Data, e2, round, producer.pubKey)
	for _, q := range quorum {
		dagX.store.add(q.data, q.hash, round+1, q.producer)
	}

	// Node Y holds E1 + E2, the E2 quorum, and the E1-citing vertex.
	dagY := build()
	dagY.store.add(e1Data, e1, round, producer.pubKey)
	dagY.store.add(e2Data, e2, round, producer.pubKey)
	for _, q := range quorum {
		dagY.store.add(q.data, q.hash, round+1, q.producer)
	}
	dagY.store.add(e1CiteData, e1Cite, round+1, producer.pubKey)

	decX := dagX.anchorStatus(round)
	decY := dagY.anchorStatus(round)

	if decX.kind != anchorCommit || decX.anchor != e2 {
		t.Fatalf("E2-only node must commit E2, got kind=%d anchor=%x", decX.kind, decX.anchor[:4])
	}
	if decY.kind != anchorCommit || decY.anchor != e2 {
		t.Fatalf("E1+E2 node must commit E2, got kind=%d anchor=%x", decY.kind, decY.anchor[:4])
	}

	// Durability: give the E2-only node the E1 evidence; the verdict must not flip.
	dagX.store.add(e1Data, e1, round, producer.pubKey)
	dagX.store.add(e1CiteData, e1Cite, round+1, producer.pubKey)
	if dec := dagX.anchorStatus(round); dec.kind != anchorCommit || dec.anchor != e2 {
		t.Fatalf("more evidence flipped a formed verdict: kind=%d anchor=%x", dec.kind, dec.anchor[:4])
	}
}

// TestAnchorStatusAbstainNeverBlames verifies that a round-N+1 vertex citing a
// different vertex of the designated producer abstains, never blames: with the
// producer equivocating and round-N+1 split two/two across E1 and E2, neither
// certifies and no blame quorum forms.
func TestAnchorStatusAbstainNeverBlames(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	e1 := addDagVertex(t, dag, producer, round, []Hash{{0x01}})
	e2 := addDagVertex(t, dag, producer, round, []Hash{{0x02}})

	// All four validators produce round-N+1 vertices: two cite E1, two cite E2.
	// Every one cites some vertex of the producer, so none is a blamer.
	cite := []Hash{e1, e1, e2, e2}
	for i, c := range vals {
		addDagVertex(t, dag, c, round+1, []Hash{cite[i]})
	}

	verdict, _ := dag.directAnchorVerdict(round)
	if verdict == verdictBlamed {
		t.Fatal("citing a different vertex of the producer must abstain, never blame")
	}
	if verdict == verdictCertified {
		t.Fatal("a two/two split must not certify")
	}
}

// TestAnchorStatusSubQuorumBlameUndecided verifies that blame requires a full
// stake quorum: with two of four citing nothing and two citing the producer's
// vertex, neither quorum forms, so the direct verdict is undecided.
func TestAnchorStatusSubQuorumBlameUndecided(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	v := addDagVertex(t, dag, producer, round, nil)

	other := others(vals, producer)
	addDagVertex(t, dag, other[0], round+1, []Hash{v}) // supporter
	addDagVertex(t, dag, other[1], round+1, []Hash{v}) // supporter
	addDagVertex(t, dag, other[2], round+1, nil)       // blamer
	addDagVertex(t, dag, producer, round+1, nil)       // blamer

	verdict, _ := dag.directAnchorVerdict(round)
	if verdict != verdictUndecided {
		t.Fatalf("expected undecided with sub-quorum blame and support, got verdict=%d", verdict)
	}
}

// layAbove adds a round of vertices citing the ones below. The designated member, if it is
// one of them, comes first, the last absent members sign nothing, and the last omitting ones of those that do
// leave the target out. It returns the round.
func layAbove(t *testing.T, dag *DAG, vals []testValidator, round uint64, below []Hash, target Hash, omitting, absent int) []Hash {
	t.Helper()

	designated, _ := dag.anchorProducerFor(round)
	members := slices.Clone(vals)
	if i := slices.IndexFunc(members, func(v testValidator) bool { return v.pubKey == designated }); i > 0 {
		members[0], members[i] = members[i], members[0]
	}
	members = members[:len(members)-absent]

	var layer []Hash
	for i, v := range members {
		parents := below
		if i >= len(members)-omitting {
			parents = withoutHash(below, target)
		}
		layer = append(layer, addDagVertex(t, dag, v, round, parents))
	}

	return layer
}

// buildSplitRound lays full rounds up to round N, then the votes of round N+1 on its
// designated vertex V: the last absent members do not vote, and omitting of the others
// leave V out. It returns V and the votes.
func buildSplitRound(t *testing.T, dag *DAG, vals []testValidator, round uint64, omitting, absent int) (v Hash, votes []Hash) {
	t.Helper()

	layFilledRounds(t, dag, vals, round)
	v = designatedVertex(t, dag, round)

	return v, layAbove(t, dag, vals, round+1, dag.store.getByRound(round), v, omitting, absent)
}

// designatedVertex returns the vertex of a round's designated member.
func designatedVertex(t *testing.T, dag *DAG, round uint64) Hash {
	t.Helper()

	producer, _ := dag.anchorProducerFor(round)
	hashes, ok := dag.store.getByRoundProducer(round, producer)
	if !ok {
		t.Fatalf("round %d: no designated vertex", round)
	}

	return hashes[0]
}

// layFilled adds a full round citing everything below, and returns it.
func layFilled(t *testing.T, dag *DAG, vals []testValidator, round uint64, below []Hash) []Hash {
	t.Helper()

	return layAbove(t, dag, vals, round, below, Hash{}, 0, 0)
}

// requireDecision fails the test unless the round has the given decision.
func requireDecision(t *testing.T, dag *DAG, round uint64, want anchorDecision) {
	t.Helper()

	if got := dag.anchorStatus(round); got != want {
		t.Fatalf("round %d decided %+v, want %+v", round, got, want)
	}
}

// TestAnchorStatusIndirectCommit verifies the indirect rule: an undecided round is
// committed when the votes behind the first certified anchor two rounds up leave a quorum
// possible for its designated vertex. The anchor of the next round, certified as well,
// settles nothing.
func TestAnchorStatusIndirectCommit(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	v, votes := buildSplitRound(t, dag, vals, round, 1, 1)
	requireDecision(t, dag, round, anchorDecision{kind: anchorWait})

	above := layFilled(t, dag, vals, round+2, votes)
	requireDecision(t, dag, round, anchorDecision{kind: anchorWait})

	layFilled(t, dag, vals, round+3, above)
	requireDecision(t, dag, round, anchorDecision{kind: anchorCommit, anchor: v})
}

// TestAnchorStatusIndirectSkip verifies the indirect rule's other branch: an undecided
// round is skipped when the votes behind that anchor leave no quorum possible, although
// some of them cite the designated vertex.
func TestAnchorStatusIndirectSkip(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	_, votes := buildSplitRound(t, dag, vals, round, 2, 0)
	layFilled(t, dag, vals, round+3, layFilled(t, dag, vals, round+2, votes))

	requireDecision(t, dag, round, anchorDecision{kind: anchorSkip})
}

// TestAnchorStatusPastALaterOpenRound has round N wait for an anchor while round N+2 is not
// certified, though the anchor of round N+3 is. A round N+2 that can never be certified, on
// any node, cannot be the resolving anchor: the scan passes it, or the cursor would stop
// for good. One that may still be certified could decide round N otherwise once the
// missing vote arrives, so the scan waits for it.
func TestAnchorStatusPastALaterOpenRound(t *testing.T) {
	tests := []struct {
		name     string // name describes the votes on round N+2
		omitting int    // omitting is how many votes leave its designated vertex out
		absent   int    // absent is how many members did not vote
		waits    bool   // waits is set when round N must wait
	}{
		{name: "split in two, every vote in", omitting: 2},
		{name: "split, a member dead", omitting: 2, absent: 1},
		{name: "blamed by a quorum", omitting: 3},
		{name: "one vote against, one missing", omitting: 1, absent: 1, waits: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			vals, dag := newDecisionDAG(t)

			const round = 3
			v, votes := buildSplitRound(t, dag, vals, round, 1, 1)
			below := layFilled(t, dag, vals, round+2, votes)
			later := layAbove(t, dag, vals, round+3, below, designatedVertex(t, dag, round+2), tt.omitting, tt.absent)
			layFilled(t, dag, vals, round+4, later)

			want := anchorDecision{kind: anchorCommit, anchor: v}
			if tt.waits {
				want = anchorDecision{kind: anchorWait}
			}
			requireDecision(t, dag, round, want)
		})
	}
}

// TestAnchorCertImpossibleEquivocatorCountsAsSupporter pins the equivocation rule:
// a producer that cites the candidate in ANY of its stored round-N+1 vertices counts
// as a possible supporter (the same union rule the direct verdict uses), never as a
// blamer. An equivocator can therefore only SHRINK the blamer set — keeping an
// otherwise-eligible round in WAIT — and can never be double-counted to manufacture a
// false certification-impossibility that would resolve past a round that could still
// certify.
func TestAnchorCertImpossibleEquivocatorCountsAsSupporter(t *testing.T) {
	vals, dag := newDecisionDAG(t)

	const round = 3
	producer := designatedProducer(t, dag, vals, round)
	v := addDagVertex(t, dag, producer, round, nil)

	other := others(vals, producer) // three non-designated validators

	// Complete round-N+1 frontier split two/two: two cite V (supporters), two cite
	// nothing of the producer (blamers). The two blamers cap achievable support at
	// 1/2 < the 2/3 quorum, so the round is certification-impossible.
	addDagVertex(t, dag, producer, round+1, []Hash{v}) // supporter
	addDagVertex(t, dag, other[0], round+1, []Hash{v}) // supporter
	addDagVertex(t, dag, other[1], round+1, nil)       // blamer
	addDagVertex(t, dag, other[2], round+1, nil)       // blamer

	if !dag.anchorCertImpossible(round) {
		t.Fatal("a complete two/two split must be certification-impossible")
	}

	// other[1] equivocates with a SECOND round-N+1 vertex that DOES cite V. By the
	// union rule it now cites a candidate, so it is a possible supporter, not a blamer.
	// Achievable support rises to 3/4 ≥ the quorum, so the round is no longer
	// certification-impossible and the scan must keep WAITing.
	addDagVertex(t, dag, other[1], round+1, []Hash{v})

	if dag.anchorCertImpossible(round) {
		t.Fatal("an equivocator that cites the candidate must not be counted as a blamer")
	}
}

// TestAnchorStatusEpochTailResolves verifies I2: a split at the last round of an
// epoch resolves via a next-epoch anchor. The forward scan crosses the boundary
// only because the one-epoch-ahead holder snapshot is frozen; without it the tail
// wedges on WAIT.
func TestAnchorStatusEpochTailResolves(t *testing.T) {
	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(4))
	defer dag.Close()
	setEqualStake(dag, vals, 25)

	// Simulate the state after the first epoch transition: epoch-1 holders frozen and
	// a one-epoch-ahead proxy frozen, so round-9 producers (epoch 2) can be weighed.
	dag.setCurrentEpoch(1)
	dag.epochHolders = snapshotOf(dag.validators)
	dag.nextEpochHolders = snapshotOf(dag.validators)
	dag.publishEpochMirror() // HoldersForEpoch resolves through the mirror, not these fields directly

	const round = 8 // last round of epoch 1 (2*epochLength); the rounds above are in epoch 2
	v, votes := buildSplitRound(t, dag, vals, round, 1, 1)
	layFilled(t, dag, vals, round+3, layFilled(t, dag, vals, round+2, votes))

	// Without the frozen next-epoch snapshot the round-9 stake set does not resolve,
	// so the tail can only WAIT.
	saved := dag.nextEpochHolders
	dag.nextEpochHolders = nil
	dag.publishEpochMirror()
	if dec := dag.anchorStatus(round); dec.kind != anchorWait {
		t.Fatalf("expected wait when the next-epoch snapshot is absent, got kind=%d", dec.kind)
	}

	// With it frozen, the split resolves across the boundary via the next-epoch anchor.
	dag.nextEpochHolders = saved
	dag.publishEpochMirror()
	dec := dag.anchorStatus(round)
	if dec.kind != anchorCommit || dec.anchor != v {
		t.Fatalf("expected epoch-tail commit(%x) via a next-epoch anchor, got kind=%d anchor=%x", v[:4], dec.kind, dec.anchor[:4])
	}
}
