package consensus

import (
	"errors"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

// damagedEntryEnv tells the test binary to read a damaged entry instead of testing.
const damagedEntryEnv = "BLUEPODS_TEST_DAMAGED_ENTRY"

// fullEntry returns a tracking entry of a replicated object with every field set.
func fullEntry() tracked {
	return tracked{
		version: 1, replication: 2, fees: 3, parentKind: objectParentKind, parent: Hash{31: 4}, childCount: 5,
		contentHash: Hash{31: 6}, createdAt: 7, modifiedAt: 8, draw: 9, drawEpoch: 10,
	}
}

// requireEveryFieldSet fails if a field of the entry is zero: one added without being
// set here would be lost unseen.
func requireEveryFieldSet(t *testing.T, entry any) {
	t.Helper()

	fields := reflect.ValueOf(entry)
	for i := range fields.NumField() {
		if fields.Field(i).IsZero() {
			t.Errorf("field %s is not set: the test does not cover it", fields.Type().Field(i).Name)
		}
	}
}

// TestTrackedEntryHasOneLength reads back an entry of each kind whole, and refuses it
// one byte shorter or longer, down to nothing.
func TestTrackedEntryHasOneLength(t *testing.T) {
	replicated := fullEntry()
	requireEveryFieldSet(t, replicated)

	singleton := replicated
	singleton.replication = 0
	singleton.contentHash, singleton.createdAt, singleton.modifiedAt = Hash{}, 0, 0
	singleton.draw, singleton.drawEpoch = 0, 0

	for name, entry := range map[string]tracked{"replicated": replicated, "singleton": singleton} {
		value := entry.encode()

		if got, err := decodeTracked(value); err != nil || got != entry {
			t.Errorf("%s: read back as %+v (%v), want %+v", name, got, err, entry)
		}
		for size := range value {
			if _, err := decodeTracked(value[:size]); err == nil {
				t.Errorf("%s: %d bytes out of %d are accepted", name, size, len(value))
			}
		}
		for extra := 1; extra <= 2*replicatedFieldsSize; extra++ {
			if _, err := decodeTracked(append(value[:len(value):len(value)], make([]byte, extra)...)); err == nil {
				t.Errorf("%s: %d bytes too many are accepted", name, extra)
			}
		}
	}
}

// TestSingletonHasNoReplicatedFields checks an entry given such fields without being
// replicated drops them: every node reads those of a singleton in its body.
func TestSingletonHasNoReplicatedFields(t *testing.T) {
	entry := fullEntry()
	entry.replication = 0

	if got := len(entry.encode()); got != trackedSize {
		t.Errorf("a singleton takes %d bytes, want %d", got, trackedSize)
	}
}

// TestReservedFieldsSurvive takes an entry whose fields are all set through every
// change the tracker makes. Nothing fills the dates and the draw, so no other test
// would see them lost.
func TestReservedFieldsSurvive(t *testing.T) {
	ot := newObjectTracker(newTrackerTestStorage(t))
	object, child, parent := Hash{0x01}, Hash{0x02}, Hash{0x03}

	want := fullEntry()
	want.childCount = 0
	ot.put(object, want)

	for _, step := range []struct {
		name   string               // name says what changes
		change func()               // change changes it through the tracker
		expect func(entry *tracked) // expect makes the same change on the expected entry
	}{
		{"a version", func() {
			ot.advanceVersions(buildTxWithMutables(t, nil, []objectRef{{id: object, version: 1}}))
		}, func(e *tracked) { e.version = 2 }},
		{"a parent", func() { ot.setParent(object, keyRootKind, parent) },
			func(e *tracked) { e.parentKind, e.parent = keyRootKind, parent }},
		{"a child gained", func() { ot.trackObject(child, 0, 0, 0, objectParentKind, object) },
			func(e *tracked) { e.childCount = 1 }},
		{"a child lost", func() { ot.deleteObject(child) }, func(e *tracked) { e.childCount = 0 }},
		{"a content", func() { ot.setContentHash(object, Hash{0xCC}) }, func(e *tracked) { e.contentHash = Hash{0xCC} }},
	} {
		step.change()
		step.expect(&want)

		if got, _ := ot.get(object); got != want {
			t.Fatalf("after %s: got %+v, want %+v", step.name, got, want)
		}
	}

	imported := newObjectTracker(newTrackerTestStorage(t))
	imported.Import(ot.Export())
	if got, _ := imported.get(object); got != want {
		t.Errorf("after an import: got %+v, want %+v", got, want)
	}
}

// TestDamagedEntryStopsTheNode reads an entry cut by one byte. The node must stop and
// name the object: read as blank, the object would be free to take.
func TestDamagedEntryStopsTheNode(t *testing.T) {
	object := Hash{0xAB, 0xCD}

	if os.Getenv(damagedEntryEnv) != "" {
		ot := newObjectTracker(newTrackerTestStorage(t))
		value := fullEntry().encode()
		_ = ot.db.Set(ot.makeKey(object), value[:len(value)-1])
		ot.getVersion(object)
		t.Fatal("still running")
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestDamagedEntryStopsTheNode$")
	cmd.Env = append(os.Environ(), damagedEntryEnv+"=1")
	output, err := cmd.CombinedOutput()

	var exit *exec.ExitError
	if !errors.As(err, &exit) || strings.Contains(string(output), "still running") {
		t.Fatalf("the node survived a damaged entry (%v):\n%s", err, output)
	}
	for _, want := range []string{"stopping the node", "abcd0000", "reason=storage_failed"} {
		if !strings.Contains(string(output), want) {
			t.Errorf("the node stopped without saying %q:\n%s", want, output)
		}
	}
}
