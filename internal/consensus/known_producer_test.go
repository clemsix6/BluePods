package consensus

import "testing"

// strangersChain builds two vertices signed by strangers, the first over the node's
// round zero and the second over the first, and a committee member's vertex that names
// only the second.
func strangersChain(t *testing.T, node *ingressNode, vals []testValidator) (chain []builtVertex, namer builtVertex) {
	t.Helper()

	low := buildVertexOver(t, newTestValidator(), 1, storedLinks(node.DAG, 0))
	tip := buildVertexOver(t, newTestValidator(), 2, []parentLink{low.link()})

	return []builtVertex{low, tip}, buildVertexOver(t, vals[1], 3, []parentLink{tip.link()})
}

// TestUnknownProducer_StoredOnlyOnceNamed delivers a chain signed by strangers, complete
// down to round zero, whose tip alone a committee member names. Whatever the order, the
// chain is stored by the delivery that completes it, and never without the namer.
func TestUnknownProducer_StoredOnlyOnceNamed(t *testing.T) {
	for name, order := range map[string][]int{
		"namer last":   {0, 1, 2},
		"namer first":  {2, 1, 0},
		"namer second": {1, 2, 0},
	} {
		t.Run(name, func(t *testing.T) {
			vals, _ := newTestValidatorSet(4)
			node := newIngressNode(t, vals)
			ingestRound(t, node.DAG, vals, 0)
			chain, namer := strangersChain(t, node, vals)
			all := append(chain, namer)

			for i, at := range order {
				all[at].deliverTo(node)
				for _, b := range all {
					if complete := i == len(order)-1; node.store.has(b.hash) != complete {
						t.Fatalf("after %d deliveries: stored = %v", i+1, !complete)
					}
				}
			}
		})
	}
}

// TestUnknownProducer_UnnamedIsNeverStored delivers strangers' vertices with every parent
// stored. They name each other, are sent several times and retried, and one is named by a
// committee member that lies about its round: none of that makes them stored.
func TestUnknownProducer_UnnamedIsNeverStored(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	ingestRound(t, node.DAG, vals, 0)
	chain, _ := strangersChain(t, node, vals)
	liar := buildVertexOver(t, vals[3], 9, []parentLink{chain[1].link()})

	for range 3 {
		for _, b := range append(chain, liar) {
			b.deliverTo(node)
		}
		node.processPendingVertices()
		node.decide()
	}

	for _, b := range append(chain, liar) {
		if node.store.has(b.hash) {
			t.Error("a vertex nobody known names was stored")
		}
	}
}

// TestUnknownProducer_NameOutlivesTheNamer drops the namer from the buffer before the
// stranger's vertex arrives, as a full share does. The vertex is still stored.
func TestUnknownProducer_NameOutlivesTheNamer(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	ingestRound(t, node.DAG, vals, 0)

	vertex := buildVertexOver(t, newTestValidator(), 1, storedLinks(node.DAG, 0))
	namer := buildVertexOver(t, vals[1], 2, []parentLink{vertex.link()})
	namer.deliverTo(node)
	node.removePendingVertex(namer.hash)

	vertex.deliverTo(node)
	if !node.store.has(vertex.hash) {
		t.Error("the vertex lost its name with the vertex that made it")
	}
}

// TestUnknownProducer_NamedByAStoredVertex gives the node a stored vertex that lacks a
// stranger's vertex among its parents, as an imported snapshot can. The commit loop names
// what the stored history lacks, which is enough for the vertex to be stored.
func TestUnknownProducer_NamedByAStoredVertex(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)
	ingestRound(t, node.DAG, vals, 0)

	vertex := buildVertexOver(t, newTestValidator(), 1, storedLinks(node.DAG, 0))
	child := buildVertexOver(t, vals[1], 2, []parentLink{vertex.link()})
	node.store.add(child.data, child.hash, 2, child.producer)

	vertex.deliverTo(node)
	if node.store.has(vertex.hash) {
		t.Fatal("setup: the vertex was stored before anything named it")
	}

	node.decide()
	node.decide()
	node.processPendingVertices()
	if !node.store.has(vertex.hash) {
		t.Error("a vertex the stored history names was not stored")
	}
}

// TestUnknownProducer_RestartForgetsNothingForGood restarts a node while a stranger's
// chain waits. The buffer and its names are gone, and delivering the same bytes again is
// enough to store everything.
func TestUnknownProducer_RestartForgetsNothingForGood(t *testing.T) {
	vals, vs := newTestValidatorSet(4)
	db := newTestStorage(t)
	open := func() *ingressNode {
		dag := New(db, vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
		dag.Close()

		return &ingressNode{DAG: dag}
	}

	before := open()
	ingestRound(t, before.DAG, vals, 0)
	chain, namer := strangersChain(t, before, vals)
	chain[1].deliverTo(before)
	namer.deliverTo(before)

	after := open()
	chain[0].deliverTo(after)
	if after.store.has(chain[0].hash) {
		t.Fatal("setup: the name survived the restart")
	}

	namer.deliverTo(after)
	chain[1].deliverTo(after)
	for _, b := range append(chain, namer) {
		if !after.store.has(b.hash) {
			t.Error("a vertex delivered again after the restart was not stored")
		}
	}
}

// TestUnknownProducer_CopyCheckedWhileStoringNeverLingers sets aside a second copy of a
// named vertex that was stored in the meantime. Its name went with the first copy, so in
// the buffer it would look like a vertex nobody names and wait for good.
func TestUnknownProducer_CopyCheckedWhileStoringNeverLingers(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	node := newIngressNode(t, vals)

	vertex := buildVertexOver(t, newTestValidator(), 0, nil)
	buildVertexOver(t, vals[1], 1, []parentLink{vertex.link()}).deliverTo(node)
	vertex.deliverTo(node)
	if !node.store.has(vertex.hash) {
		t.Fatal("setup: the vertex was not stored")
	}

	node.bufferPendingVertex(vertex.hash, vertex.data, nil)
	if load := node.pendingLoad(); load != (pendingLoad{}) {
		t.Errorf("the buffer holds %+v after everything was stored", load)
	}
}
