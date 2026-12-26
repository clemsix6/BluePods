package index

import (
	"sync/atomic"

	"github.com/zeebo/blake3"
)

const (
	// treeDepth is the number of bits in a key position. blake3 produces 256 bits, so
	// the tree is 256 levels deep and every distinct key diverges before this depth.
	treeDepth = 256

	// leafPrefix domain-separates leaf hashes: blake3(0x00 || keyHash || valueHash).
	leafPrefix = 0x00

	// internalPrefix domain-separates internal-node hashes: blake3(0x01 || left || right).
	internalPrefix = 0x01
)

// defaultHashes[d] is the root hash of a completely empty subtree rooted at depth d.
// The base defaultHashes[treeDepth] is the all-zero empty placeholder (the JMT-standard
// null value, chosen here because the brief fixes the leaf and internal hashes but not
// the empty base); each shallower level is the internal hash of two empty children, so
// defaultHashes[0] is the root of an empty tree.
//
// NORMATIVE for any external verifier: defaultHashes[treeDepth] (treeDepth = 256) is
// exactly 32 zero bytes ([32]byte{}), not the hash of anything. A client-side verifier
// must start from that same all-zero base and fold upward with internalHash(d, d) at
// each shallower depth, or its roots will never agree with this package's.
var defaultHashes = computeDefaultHashes()

// computeDefaultHashes precomputes the empty-subtree hash for every depth 0..treeDepth.
func computeDefaultHashes() [treeDepth + 1][32]byte {
	var d [treeDepth + 1][32]byte
	// d[treeDepth] stays the zero value: the canonical empty-leaf placeholder.
	for depth := treeDepth - 1; depth >= 0; depth-- {
		d[depth] = internalHash(d[depth+1], d[depth+1])
	}
	return d
}

// entry is a single key/value pair, keyed by its position. It never changes: writing a
// key again puts another entry in its place.
type entry struct {
	keyHash   [32]byte  // keyHash is blake3(key), the 256-bit position of the entry
	valueHash [32]byte  // valueHash is folded into the leaf hash: blake3(value), except in a children subtree
	value     []byte    // value is the raw stored bytes, returned verbatim by Get
	children  *childSet // children is the set whose root is value, in the children top tree only
}

// SMT is an in-memory sparse Merkle tree over blake3 key positions with JMT-style path
// compression: a subtree holding exactly one entry collapses to that entry's leaf hash.
// It materializes only the non-empty paths (see smt_inc.go) and memoizes each internal
// node's subtree hash, so a mutation dirties only its root-to-leaf path and Root rehashes
// just those nodes. The result is bit-identical to the from-scratch functional recompute
// in smt_oracle.go, which the differential test checks after every mutation. The tree is
// derived state, rebuilt by the caller, and has one writer at a time.
//
// A copy of the struct taken right after Root is a version: later writes to the original
// leave it as it is, and any number of goroutines may read it. Without that call to Root,
// reading a copy would hash nodes it shares with the original, and race with it. The zero
// value is the empty tree.
type SMT struct {
	root *node // root is the materialized tree's node at depth 0, nil for an empty tree
}

// New returns an empty SMT whose root is defaultHashes[0].
func New() *SMT {
	return &SMT{}
}

// Insert adds or overwrites the entry for key with value.
func (t *SMT) Insert(key, value []byte) {
	t.insert(&entry{
		keyHash:   blake3.Sum256(key),
		valueHash: blake3.Sum256(value),
		value:     append([]byte(nil), value...),
	})
}

// insert puts e at its position, in place of any entry already there.
func (t *SMT) insert(e *entry) {
	t.root = insertNode(t.root, 0, newLeaf(e))
}

// Delete removes the entry for key; deleting an absent key is a no-op, leaving the
// materialized tree and its cached hashes untouched.
func (t *SMT) Delete(key []byte) {
	t.root = deleteNode(t.root, 0, blake3.Sum256(key))
}

// Get returns a copy of the value stored for key and whether it is present.
func (t *SMT) Get(key []byte) ([]byte, bool) {
	e := findEntry(t.root, blake3.Sum256(key))
	if e == nil {
		return nil, false
	}
	return append([]byte(nil), e.value...), true
}

// Root returns the tree's Merkle root, rehashing only the internal nodes dirtied
// since the last call. An empty tree hashes to defaultHashes[0].
func (t *SMT) Root() [32]byte {
	return nodeHash(t.root, 0)
}

// hashCount counts leaf and internal node hashes since the last resetHashCount.
// It is an unexported test hook: the benchmark resets it, performs one update,
// and reads it back to assert a single mutation rehashes only O(log n) nodes
// rather than the whole tree. It is shared by every tree of the process, and two of
// them may hash at once although one tree never does, hence the atomic.
var hashCount atomic.Uint64

// resetHashCount zeroes the node-hash counter; tests call it before a measured
// operation.
func resetHashCount() { hashCount.Store(0) }

// readHashCount returns the number of node hashes since the last reset.
func readHashCount() uint64 { return hashCount.Load() }

// leafHash computes blake3(0x00 || keyHash || valueHash), the compressed leaf hash.
func leafHash(keyHash, valueHash [32]byte) [32]byte {
	hashCount.Add(1)
	var buf [1 + 32 + 32]byte
	buf[0] = leafPrefix
	copy(buf[1:33], keyHash[:])
	copy(buf[33:], valueHash[:])
	return blake3.Sum256(buf[:])
}

// internalHash computes blake3(0x01 || left || right), the hash of an internal node.
func internalHash(left, right [32]byte) [32]byte {
	hashCount.Add(1)
	var buf [1 + 32 + 32]byte
	buf[0] = internalPrefix
	copy(buf[1:33], left[:])
	copy(buf[33:], right[:])
	return blake3.Sum256(buf[:])
}

// bit returns the bit at position i of h, most-significant-bit first (bit 0 is the top bit
// of the first byte). This orders the tree consistently with a byte-wise sort of keyHash.
func bit(h [32]byte, i int) int {
	return int((h[i/8] >> (7 - uint(i%8))) & 1)
}
