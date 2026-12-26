package consensus

import (
	"fmt"
	"slices"
	"testing"
)

// deliveryCost is the mean number of allocations each of the vertices takes to be stored.
// Every look into the store and every pass over the buffer makes some, so it follows the
// work done without reading a clock.
func deliveryCost(node *ingressNode, vertices []builtVertex) float64 {
	next := 0

	return testing.AllocsPerRun(len(vertices)-1, func() {
		vertices[next].deliverTo(node)
		next++
	})
}

// distinctVertices signs that many vertices of round zero.
func distinctVertices(t *testing.T, v testValidator, count int) []builtVertex {
	t.Helper()

	signer := newSigner(t, v)
	vertices := make([]builtVertex, count)
	for i := range vertices {
		vertices[i] = signer.signVertexWith(0, nil, buildTestATX(t, fmt.Sprintf("vertex_%d", i), nil, nil, 0))
	}

	return vertices
}

// TestPendingCost_ArrivalIgnoresWhatWaitsForOthers stores vertices while a share is full of
// others that wait for something else. Retrying those at each arrival is what kept a late
// node of a large committee from ever catching up, with no attacker at all.
func TestPendingCost_ArrivalIgnoresWhatWaitsForOthers(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	vertices := distinctVertices(t, vals[1], 40)

	quiet, busy := newIngressNode(t, vals), newIngressNode(t, vals)
	fillShare(t, busy.DAG, vals[3], 5)

	alone, crowded := deliveryCost(quiet, vertices), deliveryCost(busy, vertices)
	if crowded > 2*alone {
		t.Errorf("an arrival makes %.0f allocations next to a full share, %.0f without it", crowded, alone)
	}
}

// TestPendingCost_EachParentIsCheckedOnce delivers the parents of a waiting vertex one by
// one, in the order it lists them. Each arrival must check the next one and none of those
// before, or the cost of a round grows with the cube of the committee.
func TestPendingCost_EachParentIsCheckedOnce(t *testing.T) {
	const width = 400

	vals, _ := newTestValidatorSet(4)
	vertices := distinctVertices(t, vals[1], width+40)
	quiet, node := newIngressNode(t, vals), newIngressNode(t, vals)

	var links []parentLink
	for _, vertex := range vertices {
		links = append(links, vertex.link())
	}
	waiting := buildVertexOver(t, vals[2], 1, links)
	waiting.deliverTo(node)
	for _, vertex := range vertices[:width] {
		vertex.deliverTo(quiet, node)
	}

	alone, awaited := deliveryCost(quiet, vertices[width:]), deliveryCost(node, vertices[width:])
	if awaited > alone+width/2 {
		t.Errorf("the arrival of an awaited parent makes %.0f allocations, %.0f when nothing waits for it", awaited, alone)
	}
	if !node.store.has(waiting.hash) {
		t.Error("the vertex was not stored once all its parents had arrived")
	}
}

// fillWithInventedNames has a validator fill its share with vertices that name as many
// invented parents as they can, each its own ones.
func fillWithInventedNames(t *testing.T, dag *DAG, v testValidator) {
	t.Helper()

	for i := 0; ; i++ {
		b := buildVertexOver(t, v, 1, inventedLinks(byte(i), maxVertexParents, v))
		if dag.pendingLoad().bytes+len(b.data) > maxPendingShareBytes {
			return
		}
		dag.AddVertex(b.data)
	}
}

// fillWithSharedNames does the same with vertices that all name the same parents, each in
// its own order.
func fillWithSharedNames(t *testing.T, dag *DAG, v testValidator) {
	t.Helper()

	links := inventedLinks(1, maxVertexParents, v)
	for i := 0; ; i++ {
		b := buildVertexOver(t, v, 1, slices.Concat(links[i:], links[:i]))
		if dag.pendingLoad().bytes+len(b.data) > maxPendingShareBytes {
			return
		}
		dag.AddVertex(b.data)
	}
}

// TestPendingCost_InventedNamesAreReadNowAndThen fills a share with invented names, below a
// vertex an honest one waits for. The real parent must be asked for again and again, the
// stalled ticks in between must cost nothing, and arrivals must not put the request off.
func TestPendingCost_InventedNamesAreReadNowAndThen(t *testing.T) {
	for name, attack := range map[string]struct {
		fill        func(t *testing.T, dag *DAG, v testValidator) // fill fills the validator's share
		least, most int                                           // least and most are the requests that many ticks may bring
	}{
		"each vertex its own parents": {fill: fillWithInventedNames, least: 3, most: 6},
		"the same parents every time": {fill: fillWithSharedNames, least: 15, most: 30},
	} {
		t.Run(name, func(t *testing.T) {
			vals, dag := newPendingDAG(t)
			attack.fill(t, dag, vals[3])

			if got := requestsInTicks(t, vals, dag, 60); got < attack.least || got > attack.most {
				t.Errorf("%d requests, want between %d and %d", got, attack.least, attack.most)
			}
		})
	}
}

// requestsInTicks adds an honest vertex that waits for a real parent, then lets stalled
// ticks go by, with now and then a pass such as an arrival can cause. It returns how many of them asked for
// something, and fails if one left the real parent out.
func requestsInTicks(t *testing.T, vals []testValidator, dag *DAG, ticks int) int {
	t.Helper()

	missing := buildOrphan(t, vals[2], 8, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 9, 0, []parentLink{linkTo(missing, vals[2])}))

	requests := 0
	for tick := range ticks {
		asked := dag.pendingMissingParents()
		if tick%5 == 0 {
			dag.refreshPendingShares() // the pass an arrival can cause
		}
		if len(asked) == 0 {
			continue
		}
		requests++
		if !slices.Contains(asked, vertexHashOf(missing)) {
			t.Fatal("a request left the real parent out")
		}
	}

	return requests
}

// TestPendingCost_HonestRoundsAreAskedForWithoutDelay buffers whole rounds of a large
// committee. Their links are as many as an attacker's, their names few: a late node must be
// able to ask again as soon as an answer can have come.
func TestPendingCost_HonestRoundsAreAskedForWithoutDelay(t *testing.T) {
	const members, last, ticks = 120, 7, 10

	net := newWindowNetwork(t, members, last)
	dag := newIngressNode(t, net.vals).DAG
	for _, round := range net.rounds[2:] {
		for _, b := range round {
			dag.AddVertex(b.data)
		}
	}

	requests := 0
	for range ticks {
		if len(dag.pendingMissingParents()) > 0 {
			requests++
		}
	}
	if requests < ticks/2 {
		t.Errorf("%d requests in %d stalled ticks", requests, ticks)
	}
}

// TestPendingCost_StrangersNamesAreNotKept sends vertices signed by a stranger, full of
// invented parents. They must leave no name and cause no request, whoever is asking.
func TestPendingCost_StrangersNamesAreNotKept(t *testing.T) {
	_, dag := newPendingDAG(t)
	stranger := newTestValidator()

	fillWithInventedNames(t, dag, stranger)
	dag.refreshPendingShares()
	if load := dag.pendingLoad(); load.entries == 0 || load.names != 0 {
		t.Errorf("the buffer holds %+v, want the stranger's vertices and no name", load)
	}
	if asked := dag.pendingMissingParents(); len(asked) != 0 {
		t.Errorf("asked for %d parents on behalf of a stranger", len(asked))
	}
}
