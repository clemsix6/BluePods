package index

import "github.com/zeebo/blake3"

// presentHash is the value hash every child leaf carries, shared by all of them
// since a child leaf holds no value of its own.
var presentHash = blake3.Sum256([]byte{presentMarker})

// childSet is one parent's children, kept in two views that always hold the
// same members: the raw IDs and the materialized subtree over them. It holds the
// tree's nodes rather than an SMT, whose entry map would only repeat the IDs.
type childSet struct {
	ids  map[[32]byte]bool // ids are the raw child IDs, which the tree's positions cannot give back
	tree *node             // tree is the children subtree over ids, nil when empty
}

// newChildSet returns a childSet with no children.
func newChildSet() *childSet {
	return &childSet{ids: make(map[[32]byte]bool)}
}

// add puts child in the set; adding a present child leaves the root unchanged.
func (s *childSet) add(child [32]byte) {
	s.ids[child] = true
	s.tree = insertNode(s.tree, 0, blake3.Sum256(child[:]), presentHash)
}

// remove takes child out of the set; removing an absent child is a no-op.
func (s *childSet) remove(child [32]byte) {
	if !s.ids[child] {
		return
	}

	delete(s.ids, child)
	s.tree = deleteNode(s.tree, 0, blake3.Sum256(child[:]))
}

// root returns the subtree root, rehashing only the nodes edits have dirtied.
func (s *childSet) root() [32]byte {
	return nodeHash(s.tree, 0)
}
