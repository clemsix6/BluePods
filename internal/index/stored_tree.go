package index

import (
	"bytes"
	"fmt"
	"slices"
)

// groupLimit is the most leaves a subtree may hold without having its halves in memory. It
// trades memory against the leaves read back per change, and no root depends on it.
const groupLimit = 16

// LeafSource reads the leaves of one tree where they are stored.
type LeafSource interface {
	// Leaves calls fn for every leaf under a prefix, in increasing key order, and returns
	// the first error fn gives. The prefix may stop at any bit.
	Leaves(under Prefix, fn func(StoredLeaf) error) error
}

// StoredTree is one version of a sparse Merkle tree whose leaves stay in storage: only the
// levels above small groups of leaves are in memory. It follows the hash rules of SMT,
// except that a leaf sits at its key itself. The zero value is the empty tree.
//
// A version never changes. Update derives another one that shares every level the change
// did not reach, so versions can be read from several goroutines at once.
type StoredTree struct {
	root *storedNode // root covers the whole tree, nil when it is empty
}

// storedNode is a subtree with at least one leaf; nil stands for an empty one. It has no
// halves when its leaves form a group, which is the case exactly when they fit in one. It
// is never written once a tree points to it.
type storedNode struct {
	hash   [32]byte    // hash is the hash of the subtree
	size   uint64      // size is the sum of the sizes of its leaves
	leaves uint64      // leaves is the number of its leaves
	left   *storedNode // left covers the keys whose next bit is zero
	right  *storedNode // right covers the keys whose next bit is one
}

// BuildStored builds the tree over every leaf of src, in one pass. Leaves are held in
// memory one first byte at a time.
func BuildStored(src LeafSource) (StoredTree, error) {
	const depth = 8
	var parts [1 << depth]*storedNode
	var pending []StoredLeaf
	flush := func() {
		if len(pending) > 0 {
			parts[pending[0].Key[0]] = buildNode(depth, pending)
			pending = pending[:0]
		}
	}

	err := readLeaves(src, Prefix{}, func(l StoredLeaf) {
		if len(pending) > 0 && pending[0].Key[0] != l.Key[0] {
			flush()
		}
		pending = append(pending, l)
	})
	if err != nil {
		return StoredTree{}, fmt.Errorf("build tree:\n%w", err)
	}
	flush()
	return StoredTree{root: joinParts(0, parts[:])}, nil
}

// Update returns the version of the tree that follows a change of the leaves. src already
// holds the leaves as they are after it, and changed names every key inserted, changed or
// removed, in any order.
func (t StoredTree) Update(src LeafSource, changed [][32]byte) (StoredTree, error) {
	sorted := slices.Clone(changed)
	slices.SortFunc(sorted, func(a, b [32]byte) int { return bytes.Compare(a[:], b[:]) })

	root, err := t.root.update(src, Prefix{}, sorted)
	if err != nil {
		return StoredTree{}, fmt.Errorf("update tree:\n%w", err)
	}
	return StoredTree{root: root}, nil
}

// Root returns the hash of the whole tree.
func (t StoredTree) Root() [32]byte {
	return t.root.subtree(0).Hash
}

// Under describes the subtree under p. src must hold the leaves this version was made
// from: it is read when p falls inside a group.
func (t StoredTree) Under(src LeafSource, p Prefix) (Subtree, error) {
	if err := p.check(); err != nil {
		return Subtree{}, err
	}
	n, depth := t.root, 0
	for ; depth < int(p.Depth) && !n.isGroup(); depth++ {
		if bit(p.Key, depth) == 0 {
			n = n.left
		} else {
			n = n.right
		}
	}
	if n == nil || depth == int(p.Depth) {
		return n.subtree(int(p.Depth)), nil
	}

	leaves, err := collectLeaves(src, p)
	if err != nil {
		return Subtree{}, fmt.Errorf("read subtree:\n%w", err)
	}
	return foldLeaves(int(p.Depth), leaves), nil
}

// isGroup reports whether the halves of n are not in memory, which holds for an empty n.
func (n *storedNode) isGroup() bool {
	return n == nil || (n.left == nil && n.right == nil)
}

// subtree describes n, whose top sits at depth.
func (n *storedNode) subtree(depth int) Subtree {
	if n == nil {
		return emptySubtree(depth)
	}
	kind := SubtreeNode
	if n.leaves == 1 {
		kind = SubtreeLeaf
	}
	return Subtree{Kind: kind, Hash: n.hash, Size: n.size, Leaves: n.leaves}
}

// update returns what n, the subtree under p, becomes once the sorted keys have changed. A
// group is read back whole; above it, only the halves that hold a changed key are replaced.
func (n *storedNode) update(src LeafSource, p Prefix, changed [][32]byte) (*storedNode, error) {
	if len(changed) == 0 {
		return n, nil
	}
	depth := int(p.Depth)
	if n.isGroup() {
		leaves, err := collectLeaves(src, p)
		if err != nil {
			return nil, err
		}
		return buildNode(depth, leaves), nil
	}

	mid := splitSorted(changed, depth, func(k [32]byte) [32]byte { return k })
	left, err := n.left.update(src, p.half(false), changed[:mid])
	if err != nil {
		return nil, err
	}
	right, err := n.right.update(src, p.half(true), changed[mid:])
	if err != nil {
		return nil, err
	}
	return joinNodes(depth, left, right), nil
}

// buildNode returns the subtree at depth that holds exactly these sorted leaves.
func buildNode(depth int, leaves []StoredLeaf) *storedNode {
	if len(leaves) <= groupLimit {
		return newStoredNode(foldLeaves(depth, leaves))
	}
	mid := splitSorted(leaves, depth, storedLeafKey)
	return joinNodes(depth, buildNode(depth+1, leaves[:mid]), buildNode(depth+1, leaves[mid:]))
}

// joinNodes returns the subtree at depth made of two halves. It lets go of the halves when
// their leaves fit in one group, so the shape in memory depends on the leaves alone.
func joinNodes(depth int, left, right *storedNode) *storedNode {
	n := newStoredNode(joinSubtrees(depth, left.subtree(depth+1), right.subtree(depth+1)))
	if n != nil && n.leaves > groupLimit {
		n.left, n.right = left, right
	}
	return n
}

// joinParts returns the subtree at depth from all of its subtrees at some lower level, in
// key order.
func joinParts(depth int, parts []*storedNode) *storedNode {
	if len(parts) == 1 {
		return parts[0]
	}
	mid := len(parts) / 2
	return joinNodes(depth, joinParts(depth+1, parts[:mid]), joinParts(depth+1, parts[mid:]))
}

// newStoredNode returns a node without halves for a subtree, nil for an empty one.
func newStoredNode(s Subtree) *storedNode {
	if s.Kind == SubtreeEmpty {
		return nil
	}
	return &storedNode{hash: s.Hash, size: s.Size, leaves: s.Leaves}
}

// collectLeaves returns the leaves of src under p.
func collectLeaves(src LeafSource, p Prefix) ([]StoredLeaf, error) {
	var out []StoredLeaf
	err := readLeaves(src, p, func(l StoredLeaf) { out = append(out, l) })
	return out, err
}

// readLeaves passes the leaves of src under p to fn. The recursion over leaves relies on
// their order, so a source that breaks it is an error rather than a wrong root.
func readLeaves(src LeafSource, p Prefix, fn func(StoredLeaf)) error {
	order := leafOrder{under: p}
	err := src.Leaves(p, func(l StoredLeaf) error {
		if err := order.accept(l.Key); err != nil {
			return err
		}
		fn(l)
		return nil
	})
	if err != nil {
		return fmt.Errorf("read leaves under %x at depth %d:\n%w", p.Key, p.Depth, err)
	}
	return nil
}
