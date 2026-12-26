package index

import (
	"fmt"
	"math/bits"
	"math/rand"
	"testing"

	"github.com/zeebo/blake3"
)

// edgeModel mirrors HierarchyTrees' edge set with plain maps, the reference the
// incrementally maintained subtrees are compared against.
type edgeModel struct {
	parentOf map[[32]byte][32]byte          // parentOf maps a child to its parent
	children map[[32]byte]map[[32]byte]bool // children maps a parent to its non-empty child set
}

// set moves child under parent.
func (m *edgeModel) set(child, parent [32]byte) {
	m.remove(child)
	if m.children[parent] == nil {
		m.children[parent] = make(map[[32]byte]bool)
	}

	m.children[parent][child] = true
	m.parentOf[child] = parent
}

// remove drops child's edge, if any.
func (m *edgeModel) remove(child [32]byte) {
	parent, ok := m.parentOf[child]
	if !ok {
		return
	}

	delete(m.parentOf, child)
	delete(m.children[parent], child)
	if len(m.children[parent]) == 0 {
		delete(m.children, parent)
	}
}

// testID derives a spread-out 32-byte ID from a label and an index.
func testID(label string, i int) [32]byte {
	return blake3.Sum256([]byte(fmt.Sprintf("%s-%d", label, i)))
}

// assertTopLeaf checks parent's top-tree leaf against a fresh build of the
// model's child set, including absence when that set is empty.
func assertTopLeaf(t *testing.T, h *HierarchyTrees, m *edgeModel, parent [32]byte, step int) {
	t.Helper()
	got, ok := h.Children.TopLeaf(parent)
	set := m.children[parent]

	if ok != (len(set) > 0) {
		t.Fatalf("step %d: top leaf present=%v with %d children", step, ok, len(set))
	}
	if ok && got != subtreeRoot(set) {
		t.Fatalf("step %d: top leaf %x != fresh build %x", step, got, subtreeRoot(set))
	}
}

// randomEdit applies one random edit to both the trees and the model, and
// returns the parents it touched. Draining phases favour removals so that
// parents empty out and grow again.
func randomEdit(rng *rand.Rand, h *HierarchyTrees, m *edgeModel, child, parent [32]byte, draining bool) [][32]byte {
	old, had := m.parentOf[child]
	touched := [][32]byte{parent}
	if had {
		touched = append(touched, old)
	}

	removeOdds := 2
	if draining {
		removeOdds = 9
	}

	switch {
	case rng.Intn(10) < removeOdds:
		h.RemoveEdge(child)
		m.remove(child)
	case had && rng.Intn(5) == 0:
		h.SetEdge(child, ObjectParentKind, old)
	default:
		h.SetEdge(child, ObjectParentKind, parent)
		m.set(child, parent)
	}

	return touched
}

// TestChildrenTree_MatchesFreshBuild drives a seeded sequence of edge inserts,
// moves, repeats and removals, and after every step requires each touched
// parent's top leaf to equal a fresh build over its child set.
func TestChildrenTree_MatchesFreshBuild(t *testing.T) {
	const steps, parents, pool, phase = 4000, 5, 60, 400
	rng := rand.New(rand.NewSource(20261226))
	h := NewHierarchyTrees()
	m := &edgeModel{parentOf: map[[32]byte][32]byte{}, children: map[[32]byte]map[[32]byte]bool{}}
	emptied, regrown := map[[32]byte]bool{}, 0

	for step := 0; step < steps; step++ {
		child, parent := testID("child", rng.Intn(pool)), testID("parent", rng.Intn(parents))
		draining := (step/phase)%2 == 1
		for _, p := range randomEdit(rng, h, m, child, parent, draining) {
			assertTopLeaf(t, h, m, p, step)
			if len(m.children[p]) == 0 {
				emptied[p] = true
			} else if emptied[p] {
				emptied[p] = false
				regrown++
			}
		}
	}

	if regrown == 0 {
		t.Fatal("no parent emptied and grew again: the sequence misses that case")
	}
}

// TestChildrenTree_EditHashesLogN asserts that adding then removing one child of
// a large parent hashes a number of nodes logarithmic in the child count.
func TestChildrenTree_EditHashesLogN(t *testing.T) {
	const n = 5000
	tree := NewChildrenTree()
	parent := testID("parent", 0)
	for i := 0; i < n; i++ {
		tree.addChild(parent, testID("child", i))
	}
	tree.Root()
	bound := uint64(2*bits.Len(uint(n)) + 32)
	extra := testID("extra", 0)

	edits := map[string]func(){
		"add":    func() { tree.addChild(parent, extra) },
		"remove": func() { tree.removeChild(parent, extra) },
	}
	for _, name := range []string{"add", "remove"} {
		resetHashCount()
		edits[name]()
		tree.Root()
		if c := readHashCount(); c > bound {
			t.Errorf("%s hashed %d nodes, want <= %d", name, c, bound)
		}
	}
}

// TestChildrenTree_OrderIndependentRoot verifies the root depends only on the
// child set, not on insertion order or on children added then removed.
func TestChildrenTree_OrderIndependentRoot(t *testing.T) {
	const n, extras = 300, 100
	parent := testID("parent", 0)
	ordered, shuffled := NewChildrenTree(), NewChildrenTree()

	for i := 0; i < n; i++ {
		ordered.addChild(parent, testID("child", i))
	}
	for i := 0; i < extras; i++ {
		shuffled.addChild(parent, testID("extra", i))
	}
	for _, i := range rand.New(rand.NewSource(7)).Perm(n) {
		shuffled.addChild(parent, testID("child", i))
	}
	for i := 0; i < extras; i++ {
		shuffled.removeChild(parent, testID("extra", i))
	}

	if ordered.Root() != shuffled.Root() {
		t.Errorf("roots differ: %x != %x", ordered.Root(), shuffled.Root())
	}
}
