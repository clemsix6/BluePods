package index

import (
	"bytes"
	"encoding/binary"
	"errors"
	"math/rand"
	"reflect"
	"slices"
	"sync"
	"testing"

	"github.com/zeebo/blake3"
)

// leafSlice is a LeafSource over leaves sorted by key.
type leafSlice []StoredLeaf

// Leaves passes the leaves under the prefix to fn, in key order.
func (s leafSlice) Leaves(under Prefix, fn func(StoredLeaf) error) error {
	i, _ := slices.BinarySearchFunc(s, under.Key, func(l StoredLeaf, key [32]byte) int {
		return bytes.Compare(l.Key[:], key[:])
	})
	for ; i < len(s) && under.contains(s[i].Key); i++ {
		if err := fn(s[i]); err != nil {
			return err
		}
	}
	return nil
}

// countingSource counts the leaves read through it.
type countingSource struct {
	LeafSource     // LeafSource is where the leaves come from
	read       int // read is the number of leaves passed on so far
}

// Leaves passes the leaves on and counts them.
func (c *countingSource) Leaves(under Prefix, fn func(StoredLeaf) error) error {
	return c.LeafSource.Leaves(under, func(l StoredLeaf) error {
		c.read++
		return fn(l)
	})
}

// sourceFunc is a LeafSource made of a function, for sources that misbehave.
type sourceFunc func(under Prefix, fn func(StoredLeaf) error) error

// Leaves calls the function.
func (f sourceFunc) Leaves(under Prefix, fn func(StoredLeaf) error) error { return f(under, fn) }

// leafModel is the set of leaves a test edits.
type leafModel map[[32]byte]StoredLeaf

// sorted returns the leaves in key order, detached from the model.
func (m leafModel) sorted() leafSlice {
	out := make(leafSlice, 0, len(m))
	for _, l := range m {
		out = append(out, l)
	}
	slices.SortFunc(out, func(a, b StoredLeaf) int { return bytes.Compare(a.Key[:], b.Key[:]) })
	return out
}

// edit inserts, changes or removes one leaf per key and returns the keys.
func (m leafModel) edit(rng *rand.Rand, keys [][32]byte, removePercent int) [][32]byte {
	for _, k := range keys {
		if rng.Intn(100) < removePercent {
			delete(m, k)
			continue
		}
		m[k] = randomLeaf(rng, k)
	}
	return keys
}

// randomLeaf returns a leaf at key with a random value and size.
func randomLeaf(rng *rand.Rand, key [32]byte) StoredLeaf {
	l := StoredLeaf{Key: key, Size: uint32(rng.Intn(5000))}
	rng.Read(l.ValueHash[:])
	return l
}

// storedKeys returns n distinct positions. One in four shares a long prefix with others,
// so splits and collapses happen far below the depth random keys reach.
func storedKeys(rng *rand.Rand, n int) [][32]byte {
	out := make([][32]byte, n)
	for i := range out {
		var seed [8]byte
		binary.BigEndian.PutUint64(seed[:], uint64(i))
		out[i] = blake3.Sum256(seed[:])
		if i%4 == 0 {
			shared := blake3.Sum256([]byte{byte(rng.Intn(40))})
			copy(out[i][:1+rng.Intn(24)], shared[:])
		}
	}
	return out
}

// pickKeys draws n keys from the pool, possibly the same one twice.
func pickKeys(rng *rand.Rand, pool [][32]byte, n int) [][32]byte {
	out := make([][32]byte, n)
	for i := range out {
		out[i] = pool[rng.Intn(len(pool))]
	}
	return out
}

// referenceEmpty holds the hash of an empty subtree at every depth, from zeros at the end
// of the key.
var referenceEmpty = func() (out [257][32]byte) {
	for d := 255; d >= 0; d-- {
		out[d] = blake3.Sum256(slices.Concat([]byte{1}, out[d+1][:], out[d+1][:]))
	}
	return out
}()

// referenceHash hashes the subtree at depth from the hash rules alone, sharing no code
// with the package: a tagged hash per leaf and per branch, and a lone leaf standing for its
// whole subtree.
func referenceHash(leaves []StoredLeaf, depth int) [32]byte {
	if len(leaves) == 1 {
		return blake3.Sum256(slices.Concat([]byte{0}, leaves[0].Key[:], leaves[0].ValueHash[:]))
	}
	if len(leaves) == 0 {
		return referenceEmpty[depth]
	}
	var sides [2][]StoredLeaf
	for _, l := range leaves {
		b := l.Key[depth/8] >> (7 - depth%8) & 1
		sides[b] = append(sides[b], l)
	}
	left, right := referenceHash(sides[0], depth+1), referenceHash(sides[1], depth+1)
	return blake3.Sum256(slices.Concat([]byte{1}, left[:], right[:]))
}

// mustBuild builds a tree or fails the test.
func mustBuild(t *testing.T, src LeafSource) StoredTree {
	t.Helper()
	tree, err := BuildStored(src)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	return tree
}

// mustUpdate updates a tree or fails the test.
func mustUpdate(t *testing.T, tree StoredTree, src LeafSource, changed [][32]byte) StoredTree {
	t.Helper()
	next, err := tree.Update(src, changed)
	if err != nil {
		t.Fatalf("update: %v", err)
	}
	return next
}

// TestStoredTreeMatchesReference edits a tree at random and compares it, after every
// batch, with the reference and with a tree built from scratch, shape in memory included.
func TestStoredTreeMatchesReference(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	pool := storedKeys(rng, 2000)
	model := leafModel{}
	var tree StoredTree
	if tree.Root() != referenceHash(nil, 0) {
		t.Fatal("the zero value is not the empty tree")
	}

	for done, step := 0, 0; done < 5000; step++ {
		n := 1 + rng.Intn(200)
		done += n
		// The share of removals swings, so the tree both fills up and nearly empties.
		changed := model.edit(rng, pickKeys(rng, pool, n), 20+60*(step/10%2))
		src := model.sorted()
		tree = mustUpdate(t, tree, src, changed)

		if tree.Root() != referenceHash(src, 0) {
			t.Fatalf("batch %d: root differs from the reference", step)
		}
		if !reflect.DeepEqual(tree, mustBuild(t, src)) {
			t.Fatalf("batch %d: tree differs from one built from scratch", step)
		}
	}
}

// TestStoredTreeOldVersionKeepsItsRoot reads an old version from other goroutines while
// new ones are derived from it: the race detector sees any write to a shared level.
func TestStoredTreeOldVersionKeepsItsRoot(t *testing.T) {
	rng := rand.New(rand.NewSource(2))
	pool := storedKeys(rng, 3000)
	model := leafModel{}
	model.edit(rng, pool, 0)
	oldLeaves := model.sorted()
	old := mustBuild(t, oldLeaves)
	root := old.Root()

	stop := make(chan struct{})
	var readers sync.WaitGroup
	for i := range 4 {
		readers.Go(func() {
			rng := rand.New(rand.NewSource(int64(i)))
			for {
				checkUnder(t, old, oldLeaves, prefixOf(pool[rng.Intn(len(pool))], 4*rng.Intn(8)))
				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}

	tree := old
	for range 50 {
		changed := model.edit(rng, pickKeys(rng, pool, 100), 50)
		tree = mustUpdate(t, tree, model.sorted(), changed)
	}
	close(stop)
	readers.Wait()

	if old.Root() != root || tree.Root() == root {
		t.Fatal("the old version moved, or the new one did not")
	}
	for depth := 0; depth <= treeDepth; depth += 4 {
		checkUnder(t, old, oldLeaves, prefixOf(pool[depth], depth))
	}
}

// checkUnder compares what a tree says of a prefix with the leaves under it.
func checkUnder(t *testing.T, tree StoredTree, src leafSlice, p Prefix) {
	t.Helper()
	var leaves []StoredLeaf
	want := Subtree{}
	_ = src.Leaves(p, func(l StoredLeaf) error {
		leaves = append(leaves, l)
		want.Size += uint64(l.Size)
		return nil
	})
	want.Leaves = uint64(len(leaves))
	want.Kind = SubtreeKind(min(len(leaves), int(SubtreeNode)))
	want.Hash = referenceHash(leaves, int(p.Depth))

	got, err := tree.Under(src, p)
	if err != nil || got != want {
		t.Errorf("under %x at %d: got %+v, %v, want %+v", p.Key, p.Depth, got, err, want)
	}
}

// TestStoredTreeUpdateIsLocal bounds the cost of one change, then checks that a tree that
// shrinks gives back the levels it held in memory.
func TestStoredTreeUpdateIsLocal(t *testing.T) {
	rng := rand.New(rand.NewSource(3))
	keys := make([][32]byte, 10_000)
	for i := range keys {
		rng.Read(keys[i][:])
	}
	model := leafModel{}
	var tree StoredTree
	for batch := range slices.Chunk(keys, 500) {
		tree = mustUpdate(t, tree, editedSource(model, rng, batch, 0), batch)
	}

	for range 20 {
		changed := pickKeys(rng, keys, 1)
		src := &countingSource{LeafSource: editedSource(model, rng, changed, 0)}
		resetHashCount()
		tree = mustUpdate(t, tree, src, changed)
		if hashes := readHashCount(); src.read > 32 || hashes > 100 {
			t.Fatalf("one change read %d leaves and hashed %d nodes", src.read, hashes)
		}
	}

	for batch := range slices.Chunk(keys, 500) {
		tree = mustUpdate(t, tree, editedSource(model, rng, batch, 100), batch)
	}
	if tree != (StoredTree{}) {
		t.Fatal("an emptied tree still holds levels in memory")
	}
}

// editedSource edits the model and returns its leaves as a source.
func editedSource(m leafModel, rng *rand.Rand, keys [][32]byte, removePercent int) leafSlice {
	m.edit(rng, keys, removePercent)
	return m.sorted()
}

// TestStoredTreeRefusesBadSource checks that a failing or unordered source gives an error
// and never a tree.
func TestStoredTreeRefusesBadSource(t *testing.T) {
	broken := errors.New("broken")
	low, high := StoredLeaf{Key: [32]byte{1}}, StoredLeaf{Key: [32]byte{2}}
	unordered := sourceFunc(func(_ Prefix, fn func(StoredLeaf) error) error {
		return errors.Join(fn(high), fn(low))
	})
	failing := sourceFunc(func(Prefix, func(StoredLeaf) error) error { return broken })

	if _, err := BuildStored(unordered); err == nil {
		t.Error("build accepted leaves out of order")
	}
	if _, err := BuildStored(failing); !errors.Is(err, broken) {
		t.Errorf("build: got %v", err)
	}
	if _, err := (StoredTree{}).Update(failing, [][32]byte{{1}}); !errors.Is(err, broken) {
		t.Errorf("update: got %v", err)
	}
	tree := mustBuild(t, leafSlice{low, high})
	if _, err := tree.Under(failing, prefixOf(low.Key, 8)); !errors.Is(err, broken) {
		t.Errorf("under: got %v", err)
	}
	if _, err := tree.Under(leafSlice{low, high}, Prefix{Depth: 6}); err == nil {
		t.Error("under accepted a depth between two levels of children")
	}
}
