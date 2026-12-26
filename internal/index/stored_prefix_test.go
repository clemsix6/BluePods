package index

import (
	"math/rand"
	"testing"
)

// prefixOf returns the prefix of the given depth that contains key.
func prefixOf(key [32]byte, depth int) Prefix {
	p := Prefix{Depth: uint16(depth)}
	for i := range depth {
		p.Key[i/8] |= key[i/8] & (0x80 >> (i % 8))
	}
	return p
}

// childrenOf returns the subtrees four levels below p, as a tree describes them.
func childrenOf(t *testing.T, tree StoredTree, src LeafSource, p Prefix) [16]Subtree {
	t.Helper()
	var out [16]Subtree
	for i := range out {
		child := Prefix{Key: p.Key, Depth: p.Depth + 4}
		child.Key[p.Depth/8] |= byte(i) << (4 - p.Depth%8)
		sub, err := tree.Under(src, child)
		if err != nil {
			t.Fatalf("under: %v", err)
		}
		out[i] = sub
	}
	return out
}

// TestSubtreeRootRefuses checks the leaves and prefixes that describe no subtree.
func TestSubtreeRootRefuses(t *testing.T) {
	a, b := StoredLeaf{Key: [32]byte{0x51}}, StoredLeaf{Key: [32]byte{0x52}}
	outside := StoredLeaf{Key: [32]byte{0x60}}
	p := Prefix{Key: [32]byte{0x50}, Depth: 4}

	if got, err := SubtreeRoot(p, []StoredLeaf{a, b}); err != nil || got != referenceHash([]StoredLeaf{a, b}, 4) {
		t.Fatalf("genuine leaves: %x, %v", got, err)
	}
	if got, err := SubtreeRoot(p, nil); err != nil || got != referenceHash(nil, 4) {
		t.Fatalf("no leaf: %x, %v", got, err)
	}

	cases := map[string]struct {
		prefix Prefix       // prefix is the subtree asked for
		leaves []StoredLeaf // leaves is what is claimed to be under it
	}{
		"outside the prefix":  {p, []StoredLeaf{a, outside}},
		"wrong order":         {p, []StoredLeaf{b, a}},
		"repeated key":        {p, []StoredLeaf{a, a}},
		"bits past the depth": {Prefix{Key: a.Key, Depth: 4}, nil},
		"depth between nodes": {Prefix{Depth: 5}, nil},
		"depth past the key":  {Prefix{Depth: 260}, nil},
	}
	for name, c := range cases {
		if _, err := SubtreeRoot(c.prefix, c.leaves); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// TestFoldChildrenMatchesUnder folds the children of random prefixes, crowded, sparse or
// empty, and checks what announcing a leaf as a node can change.
func TestFoldChildrenMatchesUnder(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	kinds := map[SubtreeKind]int{}
	for _, size := range []int{0, 1, 2, 17, 300, 3000} {
		pool := storedKeys(rng, size)
		model := leafModel{}
		model.edit(rng, pool, 0)
		src := model.sorted()
		tree := mustBuild(t, src)

		for range 300 {
			key := [32]byte{byte(rng.Intn(256))}
			if size > 0 && rng.Intn(4) > 0 {
				key = pool[rng.Intn(size)]
			}
			depth := 4 * rng.Intn(5)
			if rng.Intn(3) == 0 {
				depth = 4 * rng.Intn(treeDepth/4)
			}
			kinds[checkFold(t, tree, src, prefixOf(key, depth))]++
		}
	}
	if len(kinds) != 3 {
		t.Fatalf("only the kinds %v were folded", kinds)
	}
}

// checkFold compares a fold with the tree, tries the lie on every leaf among the children,
// and returns the kind of the prefix.
func checkFold(t *testing.T, tree StoredTree, src LeafSource, p Prefix) SubtreeKind {
	t.Helper()
	want, err := tree.Under(src, p)
	if err != nil {
		t.Fatalf("under: %v", err)
	}
	children := childrenOf(t, tree, src, p)
	if got, err := FoldChildren(p, children); err != nil || got != want.Hash {
		t.Fatalf("fold of %x at %d: %x, %v, want %x", p.Key, p.Depth, got, err, want.Hash)
	}

	for i, child := range children {
		if child.Kind != SubtreeLeaf {
			continue
		}
		lie := children
		lie[i].Kind = SubtreeNode
		// The child keeps its true hash, so a fold left unchanged misleads nobody. A lone
		// leaf stops standing for its parent, and the fold must show it.
		got, err := FoldChildren(p, lie)
		if err != nil || (want.Kind == SubtreeLeaf && got == want.Hash) {
			t.Fatalf("lone leaf announced as a node went unseen: %v", err)
		}
	}
	return want.Kind
}

// TestFoldChildrenRefuses checks that emptiness is never taken on the source's word.
func TestFoldChildrenRefuses(t *testing.T) {
	rng := rand.New(rand.NewSource(5))
	model := leafModel{}
	model.edit(rng, storedKeys(rng, 500), 0)
	src := model.sorted()
	tree := mustBuild(t, src)

	children := childrenOf(t, tree, src, Prefix{})
	for i := range children {
		lie := children
		lie[i].Kind = SubtreeEmpty
		if got, err := FoldChildren(Prefix{}, lie); err != nil || got == tree.Root() {
			t.Fatalf("child %d hidden behind the word empty went unseen: %v", i, err)
		}
	}

	var none [16]Subtree
	if _, err := FoldChildren(Prefix{Depth: treeDepth}, none); err == nil {
		t.Error("a prefix as long as the key has no children")
	}
	if _, err := FoldChildren(Prefix{Depth: 2}, none); err == nil {
		t.Error("a depth between two levels of children was accepted")
	}
	none[3].Kind = SubtreeNode + 1
	if _, err := FoldChildren(Prefix{}, none); err == nil {
		t.Error("an unknown kind was accepted")
	}
}
