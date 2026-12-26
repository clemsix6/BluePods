package consensus

import "testing"

// TestPendingShares_NameOutlivesTheVertexThatMadeIt evicts a vertex while its parent is
// in flight, then delivers the parent. It is a stranger's, and the strangers' allotment is
// full of lower rounds, so only the name left behind can hold it.
func TestPendingShares_NameOutlivesTheVertexThatMadeIt(t *testing.T) {
	vals, dag := newPendingDAG(t)
	stranger := newTestValidator()

	parent := buildOrphan(t, stranger, 4, vals[0])
	child := buildTestVertexWithParentLinks(t, vals[1], 5, 0, []parentLink{linkTo(parent, vals[0])})

	fillShare(t, dag, vals[1], 5)
	dag.AddVertex(child)
	if settledHashes(dag)[vertexHashOf(child)] {
		t.Fatal("setup: the child was not evicted")
	}

	fillShare(t, dag, newTestValidator(), 1)
	dag.AddVertex(parent)

	if !dag.isNamed(vertexHashOf(parent), 4) {
		t.Error("the name went with the vertex that made it")
	}
	if !settledHashes(dag)[vertexHashOf(parent)] {
		t.Error("the parent was dropped although a known producer's vertex named it")
	}
}

// TestPendingShares_CommitLoopNamesWhatTheStoreLacks stores a vertex that cites one of a
// removed producer, which the node does not hold. Nothing in the buffer names that
// parent, so the commit loop has to, or strangers' noise keeps it out for ever.
func TestPendingShares_CommitLoopNamesWhatTheStoreLacks(t *testing.T) {
	recoveries := map[string]func(dag *DAG, stored Hash){
		"undecided round": func(dag *DAG, _ Hash) { dag.requestMissingFrontier(1) },
		"decided anchor":  func(dag *DAG, stored Hash) { dag.requestMissingAncestors(stored) },
		"stalled anchor":  func(dag *DAG, stored Hash) { dag.onCausalStall(stored) },
	}

	for name, recover := range recoveries {
		t.Run(name, func(t *testing.T) {
			vals, dag := newPendingDAG(t)
			newPendingPeer(dag)
			removed := newTestValidator()

			late := buildOrphan(t, removed, 6, vals[0])
			child := buildTestVertexWithParentLinks(t, vals[1], 7, 0, []parentLink{linkTo(late, removed)})
			dag.store.add(child, vertexHashOf(child), 7, vals[1].pubKey)

			recover(dag, vertexHashOf(child))
			if !dag.isNamed(vertexHashOf(late), 6) {
				t.Fatal("the commit loop asked for a vertex without naming it")
			}

			fillShare(t, dag, newTestValidator(), 1)
			dag.AddVertex(late)
			if !settledHashes(dag)[vertexHashOf(late)] {
				t.Error("strangers' noise evicted a vertex the stored history lacks")
			}
		})
	}
}

// TestPendingShares_WrongRoundNamesNothing has a vertex claim another's hash at a round
// that is not its own. The claim can never hold, so it must neither name the vertex nor
// cost it the name an honest child gives.
func TestPendingShares_WrongRoundNamesNothing(t *testing.T) {
	vals, dag := newPendingDAG(t)
	stranger := newTestValidator()

	target := buildOrphan(t, stranger, 7, vals[0])
	link := []parentLink{linkTo(target, vals[0])}

	dag.AddVertex(target)
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[3], 3, 0, link))
	if dag.isNamed(vertexHashOf(target), 7) {
		t.Error("a claim at the wrong round named the vertex")
	}

	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 8, 0, link))
	if !dag.isNamed(vertexHashOf(target), 7) {
		t.Error("the honest child's name was lost to the wrong claim")
	}
}

// TestPendingShares_StoredVertexLeavesNoName completes a waiting vertex and checks that
// neither it nor its parent leaves anything behind.
func TestPendingShares_StoredVertexLeavesNoName(t *testing.T) {
	vals, dag := newPendingDAG(t)

	root := buildTestVertexWithParentLinks(t, vals[0], 0, 0, nil)
	middle := buildTestVertexWithParentLinks(t, vals[0], 1, 0, []parentLink{linkTo(root, vals[0])})
	tip := buildTestVertexWithParentLinks(t, vals[1], 2, 0, []parentLink{linkTo(middle, vals[0])})

	for _, data := range [][]byte{tip, middle, root} {
		dag.AddVertex(data)
	}

	if !dag.store.has(vertexHashOf(tip)) {
		t.Fatal("setup: the chain did not complete")
	}
	if load := dag.pendingLoad(); load != (pendingLoad{}) {
		t.Errorf("the buffer still holds %+v", load)
	}
}

// TestPendingShares_PurgeKeepsWhatRemainingVerticesName purges below a round. The names
// made by purged vertices go, and those of the vertices that stay do not, their parents
// one round under the limit included.
func TestPendingShares_PurgeKeepsWhatRemainingVerticesName(t *testing.T) {
	vals, dag := newPendingDAG(t)

	below, at := inventedLinks(1, 1, vals[0]), inventedLinks(2, 1, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 9, 0, below))
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 10, 0, at))

	if purged := dag.PurgePendingBeforeRound(10); purged != 1 {
		t.Fatalf("purged %d vertices, want 1", purged)
	}

	if dag.isNamed(below[0].hash, 8) {
		t.Error("a purged vertex still names its parent")
	}
	if !dag.isNamed(at[0].hash, 9) {
		t.Error("a remaining vertex lost the name of its parent")
	}
}

// TestPendingShares_LeftoverNamesAreBounded names many invented parents through vertices
// that then leave the buffer. The names kept must be the lowest rounds, and those of a
// vertex still waiting must all stay, whatever its round.
func TestPendingShares_LeftoverNamesAreBounded(t *testing.T) {
	vals, dag := newPendingDAG(t)

	const width = 1 << 10
	const rounds = maxPendingShareNames/width + 4
	name := func(round uint64) (Hash, []parentLink) {
		links := inventedLinks(byte(round), width, vals[0])
		data := buildTestVertexWithParentLinks(t, vals[1], round, 0, links)
		dag.AddVertex(data)
		return vertexHashOf(data), links
	}

	kept := make(map[uint64]Hash)
	for round := uint64(rounds); round >= 1; round-- {
		child, links := name(round)
		dag.removePendingVertex(child)
		kept[round] = links[0].hash
	}
	_, waiting := name(rounds + 1)
	dag.refreshPendingShares()

	if got := dag.pendingLoad().names; got != maxPendingShareNames+width {
		t.Errorf("%d names kept, want %d", got, maxPendingShareNames+width)
	}
	for round, hash := range kept {
		if want := round <= maxPendingShareNames/width; dag.isNamed(hash, round-1) != want {
			t.Errorf("name made at round %d kept = %v", round, !want)
		}
	}
	for _, link := range waiting {
		if !dag.isNamed(link.hash, rounds) {
			t.Fatal("a waiting vertex lost a name")
		}
	}
}

// TestPendingShares_EvictedVerticesNeverPileUpNames has a producer with a full share keep
// sending vertices that find no room, each naming invented parents. The names must stay
// within the cap of its share and cost an honest one nothing.
func TestPendingShares_EvictedVerticesNeverPileUpNames(t *testing.T) {
	vals, dag := newPendingDAG(t)
	malicious := vals[3]

	needed := inventedLinks(0, 3, vals[0])
	child := buildTestVertexWithParentLinks(t, vals[1], 5000, 0, needed)
	dag.AddVertex(child)
	dag.removePendingVertex(vertexHashOf(child))

	fillShare(t, dag, malicious, 1)

	// What the pass before the flood kept, one name per filler and the honest ones, is
	// backed by waiting vertices or outside the flooding share, so it comes on top.
	const width = 1 << 10
	const limit = maxPendingShareNames + maxPendingShareEntries + 3
	peak := 0
	for i := range 4 * maxPendingShareNames / width {
		dag.AddVertex(buildTestVertexWithParentLinks(t, malicious, uint64(100+i), 0, inventedLinks(byte(i+1), width, vals[0])))
		peak = max(peak, dag.pendingLoad().names)
	}

	if most := limit + limit/pendingSlack; peak > most {
		t.Errorf("names reached %d, limit %d", peak, most)
	}
	dag.refreshPendingShares()
	if got := dag.pendingLoad().names; got > limit {
		t.Errorf("%d names left once shares are applied, limit %d", got, limit)
	}
	for _, link := range needed {
		if !dag.isNamed(link.hash, 4999) {
			t.Error("a flood of names cost an honest share one of its own")
		}
	}
}

// TestPendingShares_VertexWhoseNameWasCapped delivers a stranger's vertex after the cap
// dropped its name. It waits in the common allotment like any vertex nobody names, and
// belongs to its namer's share again once the vertex that names it is delivered again.
func TestPendingShares_VertexWhoseNameWasCapped(t *testing.T) {
	vals, dag := newPendingDAG(t)

	parent := buildOrphan(t, newTestValidator(), 90, vals[0])
	child := buildTestVertexWithParentLinks(t, vals[1], 91, 0, []parentLink{linkTo(parent, vals[0])})
	dag.AddVertex(child)
	dag.removePendingVertex(vertexHashOf(child))

	const width = 1 << 10
	for i := range maxPendingShareNames / width {
		lower := buildTestVertexWithParentLinks(t, vals[1], uint64(i+1), 0, inventedLinks(byte(i), width, vals[0]))
		dag.AddVertex(lower)
		dag.removePendingVertex(vertexHashOf(lower))
	}
	dag.refreshPendingShares()

	dag.AddVertex(parent)
	if dag.isNamed(vertexHashOf(parent), 90) {
		t.Fatal("setup: the cap did not drop the name")
	}
	if !settledHashes(dag)[vertexHashOf(parent)] {
		t.Error("the vertex was not set aside with the strangers'")
	}

	dag.AddVertex(child)
	if !dag.isNamed(vertexHashOf(parent), 90) {
		t.Error("the vertex is not named again")
	}
}

// TestPendingShares_OnlyAbsentParentsAreNamed sets a vertex aside over stored parents and an
// absent one. Only that one is worth a name.
func TestPendingShares_OnlyAbsentParentsAreNamed(t *testing.T) {
	vals, dag := newPendingDAG(t)
	ingestRound(t, dag, vals, 0)

	absent := inventedLinks(1, 1, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 1, 0, append(storedLinks(dag, 0), absent...)))

	if load := dag.pendingLoad(); load.entries != 1 || load.names != 1 {
		t.Errorf("the buffer holds %+v, want one vertex and one name", load)
	}
}

// TestPendingShares_StoredParentIsNeverAskedFor stores a named parent behind the buffer's
// back, as a request that ends between two locks does. Its name must go, not be asked for.
func TestPendingShares_StoredParentIsNeverAskedFor(t *testing.T) {
	vals, dag := newPendingDAG(t)

	parent := buildTestVertexWithParentLinks(t, vals[0], 0, 0, nil)
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 1, 0, []parentLink{linkTo(parent, vals[0])}))
	if asked := dag.pendingMissingParents(); len(asked) != 1 {
		t.Fatalf("setup: asked for %d parents, want 1", len(asked))
	}

	dag.store.add(parent, vertexHashOf(parent), 0, vals[0].pubKey)
	if asked := dag.pendingMissingParents(); len(asked) != 0 {
		t.Error("a stored parent was asked for")
	}
	if dag.isNamed(vertexHashOf(parent), 0) {
		t.Error("a stored parent is still named")
	}
}

// requireChildrenIndexed fails unless each waiting vertex known to lack a parent is listed
// once under that parent, and nothing else is listed. Once the parent is there, a vertex may
// still wait, for a name.
func requireChildrenIndexed(t *testing.T, dag *DAG) {
	t.Helper()

	listed := make(map[*pendingEntry]int)
	for parent, children := range dag.pendingChildren {
		for _, child := range children {
			listed[child]++
			if absent := child.absent.Load(); absent == nil || absent.hash != parent {
				t.Error("a vertex is listed under a parent it does not wait for")
			}
			if dag.pendingVertices[child.hash] != child {
				t.Error("a vertex that left the buffer is still listed")
			}
		}
	}

	for _, entry := range dag.pendingVertices {
		if absent := entry.absent.Load(); absent != nil && !dag.store.has(absent.hash) && listed[entry] != 1 {
			t.Errorf("a waiting vertex of round %d is listed %d times", entry.round, listed[entry])
		}
	}
}

// TestPendingChildren_FollowTheBuffer moves vertices through the buffer in every way they
// can: a parent that arrives, one stored behind the buffer's back, an eviction, a
// removal while it is being checked, a purge.
func TestPendingChildren_FollowTheBuffer(t *testing.T) {
	vals, dag := newPendingDAG(t)

	first, second := buildTestVertexWithParentLinks(t, vals[0], 0, 0, nil), buildTestVertexWithParentLinks(t, vals[2], 0, 0, nil)
	links := append([]parentLink{linkTo(first, vals[0]), linkTo(second, vals[2])}, inventedLinks(1, 1, vals[0])...)
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 1, 0, links))
	requireChildrenIndexed(t, dag)

	dag.store.add(first, vertexHashOf(first), 0, vals[0].pubKey)
	dag.processPendingVertices()
	requireChildrenIndexed(t, dag)

	dag.AddVertex(second)
	requireChildrenIndexed(t, dag)

	fillShare(t, dag, vals[3], 7)
	fillShare(t, dag, vals[3], 6)
	settledHashes(dag)
	requireChildrenIndexed(t, dag)

	checked := dag.snapshotPendingSorted()[0]
	dag.removePendingVertex(checked.hash)
	dag.keepOrRefuse(checked, checked.absent.Load())
	requireChildrenIndexed(t, dag)

	dag.PurgePendingBeforeRound(7)
	requireChildrenIndexed(t, dag)
}
