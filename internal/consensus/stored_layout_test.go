package consensus

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const (
	// layoutPath is the description of what a node stores, which names its format.
	layoutPath = "../storage/layout.txt"

	// schemaDir holds the schemas of what a node encodes.
	schemaDir = "../../types"

	// vertexSchema is the schema of a stored vertex. It includes that of an object.
	vertexSchema = "vertex.fbs"
)

// entrySizes holds the sizes met for one kind of entry.
type entrySizes struct {
	keys   []int // keys are the distinct key sizes, sorted
	values []int // values are the distinct value sizes, sorted
}

// TestStoredLayout replays the crash test history and compares what the node stores, and
// the schema of a vertex, with the description its data directories are named after. A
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
	want := header + "\n\n" + describeSizes(storedSizes(t)) + "\n" + describeSchema(t, vertexSchema, make(map[string]bool))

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

// storeRareEntries writes what this history never does: a vertex set aside, the marks of a
// joiner, and the start of the strict regime.
func (n *crashNode) storeRareEntries(t *testing.T) {
	t.Helper()

	n.dag.store.markQuarantined(n.world.rounds[1][0].hash)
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

// describeSizes writes one line per kind of entry. The size of a vertex says what the
// history put in it, not how it is stored: its schema does.
func describeSizes(sizes map[string]*entrySizes) string {
	var lines []string
	for kind, s := range sizes {
		values := fmt.Sprint(s.values)
		if kind == string(prefixVertex) {
			values = "in " + vertexSchema
		}
		lines = append(lines, fmt.Sprintf("%s keys %v values %s\n", kind, s.keys, values))
	}
	slices.Sort(lines)

	return strings.Join(lines, "")
}

// describeSchema returns the definitions of a schema and of those it includes, without
// their comments. A field that the history leaves empty takes no room in what is stored,
// so the sizes do not show it. Schemas already in seen are left out.
func describeSchema(t *testing.T, name string, seen map[string]bool) string {
	t.Helper()

	if seen[name] {
		return ""
	}
	seen[name] = true

	schema, err := os.ReadFile(filepath.Join(schemaDir, name))
	if err != nil {
		t.Fatalf("read a schema: %v", err)
	}

	var included, own strings.Builder
	own.WriteString(name + "\n")
	for line := range strings.Lines(string(schema)) {
		code, _, _ := strings.Cut(line, "//")
		words := strings.Fields(code)
		switch {
		case len(words) == 0:
		case words[0] == "include":
			included.WriteString(describeSchema(t, strings.Trim(words[1], `";`), seen))
		default:
			own.WriteString(strings.Join(words, " ") + "\n")
		}
	}

	return own.String() + "\n" + included.String()
}
