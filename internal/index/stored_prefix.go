package index

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
)

const (
	// childDepth is how many levels separate a prefix from the children it is described by.
	childDepth = 4

	// childCount is the number of subtrees childDepth levels below a prefix.
	childCount = 1 << childDepth
)

// Prefix names the subtree of every key that starts with the same bits.
//
// The functions of this package that take one from outside require Depth to be a multiple
// of childDepth. A LeafSource gets no such guarantee.
type Prefix struct {
	Key   [32]byte // Key holds the shared bits; the bits past Depth are zero
	Depth uint16   // Depth is the number of shared bits
}

// StoredLeaf is what the tree reads of a stored value. Its position is its key, not the
// hash of its key.
type StoredLeaf struct {
	Key       [32]byte // Key is the position of the leaf
	ValueHash [32]byte // ValueHash is the hash of the value, folded into the leaf hash
	Size      uint32   // Size is the size of what the leaf stands for; no hash covers it
}

// SubtreeKind tells how many leaves a subtree holds, as far as the hash rules care.
type SubtreeKind uint8

const (
	SubtreeEmpty SubtreeKind = iota // SubtreeEmpty is a subtree without a leaf
	SubtreeLeaf                     // SubtreeLeaf is a subtree with a single leaf, whose hash it takes
	SubtreeNode                     // SubtreeNode is a subtree with several leaves
)

// Subtree describes what sits under a prefix. Size and Leaves guide a server and are
// covered by no hash: received from a peer, they are hints at best.
type Subtree struct {
	Kind   SubtreeKind // Kind tells an empty subtree and a single leaf from the others
	Hash   [32]byte    // Hash is the hash of the subtree
	Size   uint64      // Size is the sum of the sizes of the leaves
	Leaves uint64      // Leaves is the number of leaves
}

// SubtreeRoot returns the hash of the subtree under p from all of its leaves. It refuses
// leaves that are outside p or not in strictly increasing key order.
func SubtreeRoot(p Prefix, leaves []StoredLeaf) ([32]byte, error) {
	if err := p.check(); err != nil {
		return [32]byte{}, err
	}
	order := leafOrder{under: p}
	for _, l := range leaves {
		if err := order.accept(l.Key); err != nil {
			return [32]byte{}, err
		}
	}
	return foldLeaves(int(p.Depth), leaves).Hash, nil
}

// FoldChildren returns the hash of p from the subtrees childDepth levels below it, in key
// order. The hash of an empty child is computed here and the one announced is ignored, so
// a full subtree declared empty changes the result.
func FoldChildren(p Prefix, children [childCount]Subtree) ([32]byte, error) {
	if err := p.check(); err != nil {
		return [32]byte{}, err
	}
	below := int(p.Depth) + childDepth
	if below > treeDepth {
		return [32]byte{}, fmt.Errorf("prefix of %d bits has no room for children", p.Depth)
	}
	if err := trustNoEmpty(below, &children); err != nil {
		return [32]byte{}, err
	}

	level := children[:]
	for depth := below - 1; depth >= int(p.Depth); depth-- {
		for i := range len(level) / 2 {
			level[i] = joinSubtrees(depth, level[2*i], level[2*i+1])
		}
		level = level[:len(level)/2]
	}
	return level[0].Hash, nil
}

// trustNoEmpty replaces every child announced empty at depth by a truly empty one, and
// refuses a kind that means nothing.
func trustNoEmpty(depth int, children *[childCount]Subtree) error {
	for i, c := range children {
		if c.Kind > SubtreeNode {
			return fmt.Errorf("child %d has the unknown kind %d", i, c.Kind)
		}
		if c.Kind == SubtreeEmpty {
			children[i] = emptySubtree(depth)
		}
	}
	return nil
}

// emptySubtree describes a subtree without a leaf at depth.
func emptySubtree(depth int) Subtree {
	return Subtree{Kind: SubtreeEmpty, Hash: defaultHashes[depth]}
}

// joinSubtrees describes the subtree at depth from its two halves. A lone leaf keeps its
// own hash on the way up, which is what makes the root independent of the depth at which
// anybody stops splitting. An empty half must carry the empty hash of its depth.
func joinSubtrees(depth int, left, right Subtree) Subtree {
	switch {
	case left.Kind == SubtreeEmpty && right.Kind == SubtreeEmpty:
		return emptySubtree(depth)
	case left.Kind == SubtreeEmpty && right.Kind == SubtreeLeaf:
		return right
	case left.Kind == SubtreeLeaf && right.Kind == SubtreeEmpty:
		return left
	}
	return Subtree{
		Kind:   SubtreeNode,
		Hash:   internalHash(left.Hash, right.Hash),
		Size:   left.Size + right.Size,
		Leaves: left.Leaves + right.Leaves,
	}
}

// foldLeaves describes the subtree at depth that holds exactly these leaves, which must be
// in strictly increasing key order and agree on their bits up to depth.
func foldLeaves(depth int, leaves []StoredLeaf) Subtree {
	switch len(leaves) {
	case 0:
		return emptySubtree(depth)
	case 1:
		l := leaves[0]
		return Subtree{Kind: SubtreeLeaf, Hash: leafHash(l.Key, l.ValueHash), Size: uint64(l.Size), Leaves: 1}
	}
	mid := splitSorted(leaves, depth, storedLeafKey)
	return joinSubtrees(depth, foldLeaves(depth+1, leaves[:mid]), foldLeaves(depth+1, leaves[mid:]))
}

// storedLeafKey returns the position of a leaf.
func storedLeafKey(l StoredLeaf) [32]byte { return l.Key }

// splitSorted returns the index of the first item whose key has a one at position depth,
// given items sorted by key that agree on the bits before it.
func splitSorted[T any](items []T, depth int, key func(T) [32]byte) int {
	return sort.Search(len(items), func(i int) bool { return bit(key(items[i]), depth) == 1 })
}

// check refuses a prefix that names no node reachable by steps of childDepth levels, or
// that has several spellings because of bits set past its depth.
func (p Prefix) check() error {
	if p.Depth > treeDepth || p.Depth%childDepth != 0 {
		return fmt.Errorf("invalid prefix depth %d", p.Depth)
	}
	if !p.contains(p.Key) {
		return fmt.Errorf("prefix %x has bits set past its depth %d", p.Key, p.Depth)
	}
	return nil
}

// contains reports whether key starts with the bits of p.
func (p Prefix) contains(key [32]byte) bool {
	whole, rest := int(p.Depth/8), p.Depth%8
	if whole < len(key) {
		key[whole] &= ^byte(0xff >> rest)
		clear(key[whole+1:])
	}
	return key == p.Key
}

// half returns the prefix one bit longer that ends with a zero, or with a one.
func (p Prefix) half(one bool) Prefix {
	if one {
		p.Key[p.Depth/8] |= 0x80 >> (p.Depth % 8)
	}
	p.Depth++
	return p
}

// leafOrder checks leaves one by one: under a prefix, in strictly increasing key order.
type leafOrder struct {
	under Prefix   // under is the prefix every key must start with
	last  [32]byte // last is the latest key accepted
	any   bool     // any tells whether last is set
}

// accept returns an error if key cannot follow the keys accepted before it.
func (o *leafOrder) accept(key [32]byte) error {
	if !o.under.contains(key) {
		return fmt.Errorf("leaf %x is outside the prefix %x of %d bits", key, o.under.Key, o.under.Depth)
	}
	if o.any && bytes.Compare(key[:], o.last[:]) <= 0 {
		return errors.New("leaves are not in strictly increasing key order")
	}
	o.last, o.any = key, true
	return nil
}
