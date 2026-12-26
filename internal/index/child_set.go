package index

import "github.com/zeebo/blake3"

// presentHash is the value hash every child leaf carries: membership is all the subtree
// commits to.
var presentHash = blake3.Sum256([]byte{presentMarker})

// childSet is one parent's children, held by the subtree over them. A set never changes:
// adding or removing a child gives another one, which shares what the edit did not touch.
type childSet struct {
	tree  *node // tree is the children subtree, whose leaves store the raw child IDs
	count int   // count is the number of children
}

// with returns the set that also holds child.
func (s childSet) with(child [32]byte) childSet {
	position := blake3.Sum256(child[:])
	if findEntry(s.tree, position) != nil {
		return s
	}

	leaf := newLeaf(&entry{keyHash: position, valueHash: presentHash, value: child[:]})
	return newChildSet(insertNode(s.tree, 0, leaf), s.count+1)
}

// without returns the set that does not hold child.
func (s childSet) without(child [32]byte) childSet {
	tree := deleteNode(s.tree, 0, blake3.Sum256(child[:]))
	if tree == s.tree {
		return s
	}

	return newChildSet(tree, s.count-1)
}

// newChildSet returns the set over tree, with every hash computed: other versions of the
// index will share its nodes.
func newChildSet(tree *node, count int) childSet {
	nodeHash(tree, 0)
	return childSet{tree: tree, count: count}
}

// root returns the subtree root.
func (s childSet) root() [32]byte {
	return nodeHash(s.tree, 0)
}

// ids returns the raw child IDs, in the order of their positions in the subtree.
func (s childSet) ids() [][32]byte {
	return appendChildIDs(make([][32]byte, 0, s.count), s.tree)
}

// appendChildIDs appends to out the raw ID of every child under n.
func appendChildIDs(out [][32]byte, n *node) [][32]byte {
	if n == nil {
		return out
	}
	if n.isLeaf() {
		return append(out, [32]byte(n.entry.value))
	}

	return appendChildIDs(appendChildIDs(out, n.left), n.right)
}
