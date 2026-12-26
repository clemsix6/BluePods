package consensus

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"BluePods/internal/types"
)

// layoutPath is the description of what a node stores, which names its format.
const layoutPath = "../storage/layout.txt"

// entrySizes holds the sizes met for one kind of entry.
type entrySizes struct {
	keys   []int // keys are the distinct key sizes, sorted
	values []int // values are the distinct value sizes, sorted
}

// TestStoredLayout replays the crash test history and compares the kinds and sizes of
// what the node stores with the description its data directories are named after. A
// change made without rewriting that description would let a node open a directory it
// misreads.
func TestStoredLayout(t *testing.T) {
	written, err := os.ReadFile(layoutPath)
	if err != nil {
		t.Fatalf("read the layout: %v", err)
	}

	header, _, found := strings.Cut(string(written), "\n\n")
	if !found {
		t.Fatal("the layout has no header followed by an empty line")
	}
	want := header + "\n\n" + describeLayout(storedSizes(t))

	if string(written) == want {
		return
	}
	if os.Getenv("UPDATE_LAYOUT") == "" {
		t.Fatalf("what a node stores is no longer what %s says. Write it again with UPDATE_LAYOUT=1, so that directories written before are refused. Expected:\n%s", layoutPath, want)
	}
	if err := os.WriteFile(layoutPath, []byte(want), 0644); err != nil {
		t.Fatalf("write the layout: %v", err)
	}
}

// storedSizes replays the history and gathers the sizes of every entry the node holds
// after each round, so that those which only live for a few rounds are seen too.
func storedSizes(t *testing.T) map[string]*entrySizes {
	t.Helper()

	w := newCrashWorld(t)
	n := openCrashNode(t, w, t.TempDir())
	defer n.close(t)

	n.seedLedger()

	sizes := make(map[string]*entrySizes)
	for round := range w.rounds {
		n.receive(round)
		n.commit(func() { n.gatherSizes(t, sizes) })
	}

	n.storeRareEntries(t)
	n.gatherSizes(t, sizes)

	return sizes
}

// storeRareEntries writes what this history never does: a vertex set aside, the proof of
// a fault, the marks of a joiner, and the start of the strict regime.
func (n *crashNode) storeRareEntries(t *testing.T) {
	t.Helper()

	v := n.world.rounds[1][0]
	n.dag.store.markQuarantined(v.hash)

	record, _ := verifiableEvidence(types.GetRootAsVertex(v.data, 0), Hash{1})
	n.dag.store.putFault(v.hash, record.encode())

	n.dag.store.saveCommitFloor(1)
	n.dag.strictLatched = true
	if err := errors.Join(MarkStateAdopted(n.db), n.db.SetBatch(n.dag.epochStateKVs())); err != nil {
		t.Fatalf("store the rare entries: %v", err)
	}
}

// gatherSizes adds the sizes of every stored entry to sizes, under the name of its kind.
func (n *crashNode) gatherSizes(t *testing.T, sizes map[string]*entrySizes) {
	t.Helper()

	err := n.db.IteratePrefix(nil, func(key, value []byte) error {
		kind := entryKind(key)
		if sizes[kind] == nil {
			sizes[kind] = &entrySizes{}
		}
		sizes[kind].keys = addSize(sizes[kind].keys, len(key))
		sizes[kind].values = addSize(sizes[kind].values, len(value))
		return nil
	})
	if err != nil {
		t.Fatalf("read the storage: %v", err)
	}
}

// entryKind names the kind of an entry: the whole key for a single value of the node,
// the prefix for a family.
func entryKind(key []byte) string {
	if bytes.HasPrefix(key, prefixMeta) {
		return string(key)
	}

	return string(key[:bytes.IndexAny(key, ":/")+1])
}

// addSize inserts size into a sorted list, once.
func addSize(sizes []int, size int) []int {
	at, found := slices.BinarySearch(sizes, size)
	if found {
		return sizes
	}

	return slices.Insert(sizes, at, size)
}

// describeLayout writes one line per kind of entry, then the fields of an object, whose
// encoding leaves out those that hold their default value.
func describeLayout(sizes map[string]*entrySizes) string {
	var lines []string
	for kind, s := range sizes {
		lines = append(lines, fmt.Sprintf("%s keys %v values %v\n", kind, s.keys, s.values))
	}
	slices.Sort(lines)

	object := reflect.TypeOf(types.ObjectT{})
	for i := range object.NumField() {
		lines = append(lines, fmt.Sprintf("object field %s %s\n", object.Field(i).Name, object.Field(i).Type))
	}

	return strings.Join(lines, "")
}
