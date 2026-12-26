package consensus

import (
	"sync"
	"testing"
	"time"

	"BluePods/internal/types"
)

// linkTo returns a link to a serialized vertex that attributes it to the producer.
// Nothing checks the attribution while the parent is absent, so a link to a stranger's
// vertex that names a known producer makes the child wait for it.
func linkTo(data []byte, v testValidator) parentLink {
	return parentLink{hash: vertexHashOf(data), producer: v.pubKey}
}

// settledHashes returns what the buffer holds once shares are applied.
func settledHashes(dag *DAG) map[Hash]bool {
	dag.refreshPendingShares()

	return pendingHashes(dag)
}

// TestPendingShares_EntryHeldTwiceSurvivesOneEviction fills the signer's share under a
// vertex, once with nobody else naming it and once with a peer that does.
func TestPendingShares_EntryHeldTwiceSurvivesOneEviction(t *testing.T) {
	for _, named := range []bool{false, true} {
		vals, dag := newPendingDAG(t)

		held := buildOrphan(t, vals[3], 8, vals[0])
		dag.AddVertex(held)
		if named {
			dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 9, 0, []parentLink{linkTo(held, vals[3])}))
		}

		fillShare(t, dag, vals[3], 2)

		if got := settledHashes(dag)[vertexHashOf(held)]; got != named {
			t.Errorf("named by a peer = %v: entry held = %v", named, got)
		}
	}
}

// TestPendingShares_StrangersNoiseNeverReachesANamedChain delivers a stranger's chain
// from its bottom up under a flood of lower rounds. It lives in the common allotment
// until a known producer names its tip, which must cover the whole chain at once.
func TestPendingShares_StrangersNoiseNeverReachesANamedChain(t *testing.T) {
	vals, dag := newPendingDAG(t)
	stranger := newTestValidator()

	chain := [][]byte{buildOrphan(t, stranger, 10, vals[0])}
	for round := uint64(11); round < 14; round++ {
		below := linkTo(chain[len(chain)-1], vals[0])
		chain = append(chain, buildTestVertexWithParentLinks(t, stranger, round, 0, []parentLink{below}))
	}
	unnamed := buildOrphan(t, stranger, 9, vals[0])

	dag.AddVertex(unnamed)
	for _, data := range chain {
		dag.AddVertex(data)
	}
	if dag.isNamed(vertexHashOf(chain[0]), 10) {
		t.Fatal("a stranger named a vertex")
	}

	tip := linkTo(chain[len(chain)-1], vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 14, 0, []parentLink{tip}))
	for i, data := range chain {
		if !dag.isNamed(vertexHashOf(data), uint64(10+i)) {
			t.Errorf("link %d of the chain is not named", i)
		}
	}

	fillShare(t, dag, newTestValidator(), 1)
	held := settledHashes(dag)
	for i, data := range chain {
		if !held[vertexHashOf(data)] {
			t.Errorf("link %d of the chain was evicted by noise", i)
		}
	}
	if held[vertexHashOf(unnamed)] {
		t.Error("a vertex nobody names outlived lower rounds in a full allotment")
	}
}

// TestPendingShares_FollowTheValidatorSet registers a producer whose vertex already
// waits, then removes it, with a vertex it shares with a peer and one it names alone.
func TestPendingShares_FollowTheValidatorSet(t *testing.T) {
	vals, dag := newPendingDAG(t)
	joiner, stranger := newTestValidator(), newTestValidator()

	alone := buildOrphan(t, stranger, 7, vals[0])
	shared := buildOrphan(t, stranger, 7, vals[1])
	shared = buildTestVertexWithParentLinks(t, stranger, 7, 0, []parentLink{linkTo(shared, vals[0])})
	both := []parentLink{linkTo(alone, vals[0]), linkTo(shared, vals[0])}

	dag.AddVertex(alone)
	dag.AddVertex(shared)
	dag.AddVertex(buildTestVertexWithParentLinks(t, joiner, 8, 0, both))
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 8, 0, both[1:]))

	check := func(when string, wantAlone bool) {
		t.Helper()
		if got := dag.isNamed(vertexHashOf(alone), 7); got != wantAlone {
			t.Errorf("%s: vertex only the joiner names, named = %v", when, got)
		}
		if !dag.isNamed(vertexHashOf(shared), 7) {
			t.Errorf("%s: vertex a peer names too is not named", when)
		}
	}

	check("before registration", false)
	dag.AddValidator(joiner.pubKey, "", [48]byte{})
	check("after registration", true)

	dag.pendingRemovals[joiner.pubKey] = true
	if removed := dag.applyPendingRemovals(); len(removed) != 1 {
		t.Fatal("setup: the joiner was not removed")
	}
	check("after removal", false)

	fillShare(t, dag, newTestValidator(), 1)
	held := settledHashes(dag)
	if held[vertexHashOf(alone)] || !held[vertexHashOf(shared)] {
		t.Errorf("after removal: held alone = %v, shared = %v", held[vertexHashOf(alone)], held[vertexHashOf(shared)])
	}
}

// TestPendingShares_ReturningProducerNamesAgain removes a producer while a vertex of its own
// waits, then registers it again. What that vertex names must be named and asked for again.
func TestPendingShares_ReturningProducerNamesAgain(t *testing.T) {
	vals, dag := newPendingDAG(t)
	named := inventedLinks(1, 1, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 5, 0, named))

	dag.validators.Remove(vals[1].pubKey)
	dag.refreshPendingShares()
	if dag.isNamed(named[0].hash, 4) {
		t.Fatal("setup: the name survived the removal")
	}

	dag.AddValidator(vals[1].pubKey, "", [48]byte{})
	if !dag.isNamed(named[0].hash, 4) {
		t.Error("the producer came back and its waiting vertex names nothing")
	}
}

// TestPendingShares_SlotIsNotInherited replaces a removed producer with another in a
// committee wide enough to need several words. What the first one named alone must not
// become the history of the second.
func TestPendingShares_SlotIsNotInherited(t *testing.T) {
	vals, dag := newPendingDAG(t)
	for range 3 * slotWord {
		v := newTestValidator()
		dag.validators.Add(v.pubKey, "", [48]byte{})
		dag.AddVertex(buildOrphan(t, v, 3, vals[0]))
	}

	leaving, arriving := newTestValidator(), newTestValidator()
	dag.AddValidator(leaving.pubKey, "", [48]byte{})
	named := inventedLinks(1, 1, vals[0])
	child := buildTestVertexWithParentLinks(t, leaving, 5, 0, named)
	dag.AddVertex(child)
	dag.removePendingVertex(vertexHashOf(child))

	dag.validators.Remove(leaving.pubKey)
	dag.refreshPendingShares()
	dag.AddValidator(arriving.pubKey, "", [48]byte{})
	dag.AddVertex(buildOrphan(t, arriving, 3, vals[0]))

	if dag.isNamed(named[0].hash, 4) {
		t.Error("a name survived the share that made it")
	}
}

// TestPendingShares_FloodStaysNearTheBound floods the node without ever asking for the
// shares to be applied, empties the buffer, and floods it again. It may only overshoot by
// the slack, and a buffer that emptied must not remember how large it was.
func TestPendingShares_FloodStaysNearTheBound(t *testing.T) {
	vals, dag := newPendingDAG(t)
	const limit = maxPendingShareEntries + maxPendingShareEntries/pendingSlack

	flood := func(count int, vs ...testValidator) (peak int) {
		for i := range count {
			dag.AddVertex(buildOrphan(t, vs[i%len(vs)], uint64(i+1), vals[0]))
			peak = max(peak, dag.pendingLoad().entries)
		}

		return peak
	}

	if peak := flood(2*limit, newTestValidator()); peak > limit {
		t.Errorf("one share reached %d entries, limit %d", peak, limit)
	}
	if peak := flood(4*limit, vals...); peak < 3*maxPendingShareEntries {
		t.Fatalf("setup: the known producers only filled %d entries", peak)
	}

	for hash := range pendingHashes(dag) {
		dag.removePendingVertex(hash)
	}
	if peak := flood(2*limit, newTestValidator()); peak > limit {
		t.Errorf("after emptying, one share reached %d entries, limit %d", peak, limit)
	}
}

// TestPendingShares_ConcurrentUse drives ingress, the commit loop's requests and changes
// of the validator set together, for the race detector to watch.
func TestPendingShares_ConcurrentUse(t *testing.T) {
	vals, dag := newPendingDAG(t)
	newPendingPeer(dag)
	joiner := newTestValidator()
	dag.AddVertex(buildOrphan(t, joiner, 3, vals[0]))

	var wg sync.WaitGroup
	for _, v := range vals {
		wg.Go(func() {
			for round := uint64(1); round < 100; round++ {
				dag.AddVertex(buildOrphan(t, v, round, vals[0]))
				dag.isNamed(Hash{}, round)
			}
		})
	}
	wg.Go(func() {
		for range 20 {
			dag.commitMu.Lock()
			dag.onWaitStall(1)
			dag.commitMu.Unlock()
		}
	})
	wg.Go(func() {
		dag.AddValidator(joiner.pubKey, "", [48]byte{})
		dag.processPendingVertices()
	})
	wg.Wait()

	if got := len(settledHashes(dag)); got != 4*99+1 {
		t.Errorf("%d entries held, want %d", got, 4*99+1)
	}
}

// TestShareRoom_KeepsTheStartOfTheOrder offers a share an item that does not fit, then a
// smaller one that would. A share that took it would hold high rounds and lack a lower one.
func TestShareRoom_KeepsTheStartOfTheOrder(t *testing.T) {
	room := shareRoom{count: 10, bytes: 100}
	holder := producerSet{}.with(reservedSlots)

	for i, offer := range []struct {
		size  int  // size is the size of the item offered
		taken bool // taken is whether the share has to take it
	}{{size: 60, taken: true}, {size: 50}, {size: 10}} {
		if taken := !room.admit(holder, offer.size).empty(); taken != offer.taken {
			t.Errorf("item %d of %d bytes: taken %v, want %v", i, offer.size, taken, offer.taken)
		}
	}
}

// TestPendingShares_RegistrationNamesAtOnce commits the registration of a producer whose
// vertex waits and names a stranger's. That one waited for nothing but a name, and must be
// stored without any other event.
func TestPendingShares_RegistrationNamesAtOnce(t *testing.T) {
	vals, dag := newPendingDAG(t)
	ingestRound(t, dag, vals, 0)

	newcomer, stranger := newTestValidator(), newTestValidator()
	named := buildTestVertexWithParentLinks(t, stranger, 1, 0, storedLinks(dag, 0))
	dag.AddVertex(named)
	dag.AddVertex(buildTestVertexWithParentLinks(t, newcomer, 2, 0, append(inventedLinks(1, 1, vals[0]), linkTo(named, stranger))))

	key := testRegistrationBLSKey(t, newcomer.pubKey)
	atx := buildRegisterATX(t, newcomer.pubKey, testSystemPod, "quic://newcomer:9090",
		key.PublicKeyBytes(), key.ProveKeyPossession(newcomer.pubKey))
	if reason := dag.handleRegisterValidator(types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil), 1); reason != "" {
		t.Fatalf("setup: the registration was refused: %s", reason)
	}

	deadline := time.Now().Add(livenessTimeout / 2)
	for !dag.store.has(vertexHashOf(named)) {
		if time.Now().After(deadline) {
			t.Fatal("the named vertex still waits after the registration")
		}
		time.Sleep(time.Millisecond)
	}
}
