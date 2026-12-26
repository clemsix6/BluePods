package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cockroachdb/pebble/vfs"
)

// iterable is anything a test can list the content of.
type iterable interface {
	IteratePrefix(prefix []byte, fn func(key, value []byte) error) error
}

// dump lists everything src holds, in order, as "key=value".
func dump(t *testing.T, src iterable) string {
	t.Helper()

	return dumpPrefix(t, src, "")
}

// dumpPrefix lists what src holds under prefix, in order, as "key=value".
func dumpPrefix(t *testing.T, src iterable, prefix string) string {
	t.Helper()

	var pairs []string
	err := src.IteratePrefix([]byte(prefix), func(key, value []byte) error {
		pairs = append(pairs, string(key)+"="+string(value))
		return nil
	})
	if err != nil {
		t.Fatalf("iterate: %v", err)
	}

	return strings.Join(pairs, " ")
}

// requireGet checks the value a reader returns for key; an empty want means the
// key must be absent.
func requireGet(t *testing.T, who string, get func([]byte) ([]byte, error), key, want string) {
	t.Helper()

	got, err := get([]byte(key))
	if err != nil {
		t.Fatalf("%s: Get(%q): %v", who, key, err)
	}
	if string(got) != want || (want == "") != (got == nil) {
		t.Errorf("%s: Get(%q) = %q, want %q", who, key, got, want)
	}
}

// TestLedgerRoundSeesItsOwnWrites covers every way a round can change a key that
// was already there or not, by point read and by iteration, before and after the
// round is written.
func TestLedgerRoundSeesItsOwnWrites(t *testing.T) {
	s, cleanup := newTestStorage(t)
	defer cleanup()

	l := s.Ledger()
	_ = l.SetBatch([]KeyValue{
		{Key: []byte("k1"), Value: []byte("old")},
		{Key: []byte("k3"), Value: []byte("old")},
		{Key: []byte("k5"), Value: []byte("old")},
		{Key: []byte("other"), Value: []byte("old")},
	})

	l.Begin()
	_ = l.Set([]byte("k3"), []byte("new"))
	_ = l.Delete([]byte("k5"))
	_ = l.SetBatch([]KeyValue{
		{Key: []byte("k2"), Value: []byte("new")},
		{Key: []byte("k4"), Value: []byte("new")},
	})
	_ = l.Delete([]byte("k4"))
	_ = l.Set([]byte("k4"), []byte("again"))
	_ = l.Delete([]byte("never-there"))

	const during, before = "k1=old k2=new k3=new k4=again", "k1=old k3=old k5=old other=old"

	requireGet(t, "round", l.Get, "k1", "old")
	requireGet(t, "round", l.Get, "k3", "new")
	requireGet(t, "round", l.Get, "k4", "again")
	requireGet(t, "round", l.Get, "k5", "")
	requireGet(t, "round", l.Get, "k6", "")
	if got := dumpPrefix(t, l, "k"); got != during {
		t.Errorf("round holds %q, want %q", got, during)
	}

	requireGet(t, "storage during the round", s.Get, "k3", "old")
	if got := dump(t, s); got != before {
		t.Errorf("storage shows an unfinished round: %q, want %q", got, before)
	}

	snap := s.Snapshot()
	defer snap.Close()

	l.Commit()

	if got := dump(t, s); got != during+" other=old" {
		t.Errorf("storage after the round holds %q, want %q", got, during+" other=old")
	}
	if got := dumpPrefix(t, l, "k"); got != during {
		t.Errorf("ledger after the round holds %q, want %q", got, during)
	}
	if got := dump(t, snap); got != before {
		t.Errorf("snapshot taken during the round shows it: %q, want %q", got, before)
	}
}

// TestLedgerRoundIsLostWhole closes the storage with a round open, as a crash
// would: nothing of that round survives, everything before it does, and what was
// written beside the round is kept.
func TestLedgerRoundIsLostWhole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db")
	s, err := New(path)
	if err != nil {
		t.Fatal(err)
	}

	l := s.Ledger()
	l.Begin()
	_ = l.Set([]byte("k1"), []byte("first"))
	l.Commit()

	l.Begin()
	_ = l.Set([]byte("k1"), []byte("second"))
	_ = l.Set([]byte("k2"), []byte("second"))
	_ = s.Set([]byte("received"), []byte("beside"))
	if err := s.Close(); err != nil {
		t.Fatalf("close: %v", err)
	}

	reopened, err := New(path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()

	if got, want := dump(t, reopened), "k1=first received=beside"; got != want {
		t.Errorf("reopened storage holds %q, want %q", got, want)
	}
}

// TestLedgerRoundIsNeverTorn cuts the write-ahead log at every byte, which is all
// a power loss in the middle of a write can do, and checks that each round is
// there in full or not at all, and never without the ones before it.
func TestLedgerRoundIsNeverTorn(t *testing.T) {
	disk := vfs.NewMem()
	s, err := open("db", disk)
	if err != nil {
		t.Fatal(err)
	}

	complete := map[string]bool{"": true}
	for round := range 3 {
		s.Ledger().Begin()
		for key := range 4 {
			_ = s.Ledger().Set(fmt.Appendf(nil, "k%d", key), fmt.Appendf(nil, "round-%d", round))
		}
		s.Ledger().Commit()
		complete[dump(t, s)] = true
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	requireCutsLeave(t, disk, complete)
}

// requireCutsLeave restarts a closed storage on its write-ahead log cut at every
// byte: each cut must leave one of the complete states, and each of them must be
// reachable.
func requireCutsLeave(t *testing.T, disk vfs.FS, complete map[string]bool) {
	t.Helper()

	path, log := readOnlyLog(t, disk)
	survived := make(map[string]bool)
	for size := range len(log) + 1 {
		got := reopenWithLog(t, disk, path, log[:size])
		if !complete[got] {
			t.Errorf("log cut at %d of %d bytes leaves a torn state: %q", size, len(log), got)
		}
		survived[got] = true
	}
	if len(survived) != len(complete) {
		t.Errorf("the cuts left %d different states, want all %d complete ones", len(survived), len(complete))
	}
}

// readOnlyLog returns the path and content of the only write-ahead log on disk.
func readOnlyLog(t *testing.T, disk vfs.FS) (path string, content []byte) {
	t.Helper()

	names, err := disk.List("db")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		if !strings.HasSuffix(name, ".log") {
			continue
		}
		if path != "" {
			t.Fatalf("several write-ahead logs: %v", names)
		}
		path = disk.PathJoin("db", name)
	}

	file, err := disk.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if content, err = io.ReadAll(file); err != nil {
		t.Fatal(err)
	}

	return path, content
}

// reopenWithLog lists what a storage holds when it restarts on a copy of disk
// whose write-ahead log is replaced by log.
func reopenWithLog(t *testing.T, disk vfs.FS, path string, log []byte) string {
	t.Helper()

	restarted := vfs.NewMem()
	if _, err := vfs.Clone(disk, restarted, "db", "db"); err != nil {
		t.Fatal(err)
	}
	file, err := restarted.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	// The in-memory file scrambles the buffer it is given when the race detector
	// is on, so it gets a copy.
	if _, err := file.Write(bytes.Clone(log)); err != nil {
		t.Fatal(err)
	}
	file.Close()

	s, err := open("db", restarted)
	if err != nil {
		t.Fatalf("restart on a log of %d bytes: %v", len(log), err)
	}
	defer s.Close()

	return dump(t, s)
}

// TestLedgerConcurrentReaders reads from other goroutines while rounds follow one
// another. The race detector checks the access, and the test that an outside
// reader never sees half of a round.
func TestLedgerConcurrentReaders(t *testing.T) {
	s, cleanup := newTestStorage(t)
	defer cleanup()

	l := s.Ledger()
	stop := make(chan struct{})
	var readers sync.WaitGroup

	read := func(check func()) {
		readers.Go(func() {
			for {
				// Checked first: the rounds can all be over before this starts.
				check()

				select {
				case <-stop:
					return
				default:
				}
			}
		})
	}

	read(func() { _, _ = l.Get([]byte("k1")) })
	read(func() { _ = dumpPrefix(t, l, "k") })
	read(func() { _ = l.Set([]byte("fetched"), []byte("from a peer")) })
	read(func() {
		snap := s.Snapshot()
		defer snap.Close()

		values := make(map[string]bool)
		_ = snap.IteratePrefix([]byte("k"), func(_, value []byte) error {
			values[string(value)] = true
			return nil
		})
		if len(values) > 1 {
			t.Errorf("a snapshot mixes rounds: %v", values)
		}
	})

	for round := range 300 {
		l.Begin()
		for _, key := range []string{"k1", "k2", "k3"} {
			_ = l.Set([]byte(key), fmt.Appendf(nil, "%d", round))
		}
		l.Commit()
	}

	close(stop)
	readers.Wait()
	requireGet(t, "storage", s.Get, "fetched", "from a peer")
}

// TestLedgerIterationStopsOnCallbackError checks the one error iterations return.
func TestLedgerIterationStopsOnCallbackError(t *testing.T) {
	s, cleanup := newTestStorage(t)
	defer cleanup()

	l := s.Ledger()
	l.Begin()
	defer l.Commit()
	_ = l.Set([]byte("k1"), []byte("1"))
	_ = l.Set([]byte("k2"), []byte("2"))

	enough, visited := errors.New("enough"), 0
	err := l.IteratePrefix([]byte("k"), func(_, _ []byte) error {
		visited++
		return enough
	})
	if !errors.Is(err, enough) || visited != 1 {
		t.Errorf("got error %v after %d keys, want %v after 1", err, visited, enough)
	}
}

// TestLedgerScanLeavesRoomForWrites checks that a scan longer than a chunk visits
// every pair in order, wherever it is stored, while the round keeps writing. A
// scan that held the ledger would block the first of those writes for good.
func TestLedgerScanLeavesRoomForWrites(t *testing.T) {
	s, err := open("scan", vfs.NewMem())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer s.Close()

	const pairs = 2*scanChunk + 1
	key := func(i int) string { return fmt.Sprintf("k%06d", i) }

	l := s.Ledger()
	l.Begin()
	defer l.Commit()
	for i := range pairs {
		write := l.Set
		if i%2 == 0 {
			write = s.Set
		}
		_ = write([]byte(key(i)), []byte("v"))
	}

	visited := 0
	err = l.IteratePrefix([]byte("k"), func(got, _ []byte) error {
		if string(got) != key(visited) {
			return fmt.Errorf("pair %d is %q, want %q", visited, got, key(visited))
		}
		visited++

		return writeWithin(l, []byte("other"), 5*time.Second)
	})
	if err != nil || visited != pairs {
		t.Errorf("visited %d pairs out of %d: %v", visited, pairs, err)
	}
}

// writeWithin writes key through the ledger, and gives up after a delay.
func writeWithin(l *Ledger, key []byte, delay time.Duration) error {
	written := make(chan struct{})
	go func() {
		_ = l.Set(key, []byte("v"))
		close(written)
	}()

	select {
	case <-written:
		return nil
	case <-time.After(delay):
		return errors.New("the scan holds the ledger")
	}
}

// TestLedgerRefusesMisuse checks that a round opened twice, or closed without
// being open, is caught instead of silently merging or losing writes.
func TestLedgerRefusesMisuse(t *testing.T) {
	s, cleanup := newTestStorage(t)
	defer cleanup()

	requirePanic := func(name string, fn func()) {
		defer func() {
			if recover() == nil {
				t.Errorf("%s did not panic", name)
			}
		}()
		fn()
	}

	l := s.Ledger()
	requirePanic("closing a round that is not open", l.Commit)
	l.Begin()
	requirePanic("opening a second round", l.Begin)
	l.Commit()
}

// TestLedgerDeletePrefix drops more keys than a scan reads at once, inside a round and
// outside one. The round must see them gone at once, the disk only once it is committed,
// and the neighbours on both sides must stay.
func TestLedgerDeletePrefix(t *testing.T) {
	const count = 2*scanChunk + 1

	s, err := New(t.TempDir())
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer func() { _ = s.Close() }()
	l := s.Ledger()

	left := func(read func([]byte, func(_, _ []byte) error) error, prefix string) (keys int) {
		_ = read([]byte(prefix), func(_, _ []byte) error { keys++; return nil })
		return keys
	}

	for _, prefix := range []string{"a", "b", "c", "d"} {
		pairs := make([]KeyValue, count)
		for i := range pairs {
			pairs[i] = KeyValue{Key: fmt.Appendf(nil, "%s%05d", prefix, i), Value: []byte{1}}
		}
		_ = l.SetBatch(pairs)
	}

	l.Begin()
	_ = l.DeletePrefix([]byte("b"))
	if inRound, onDisk := left(l.IteratePrefix, "b"), left(s.IteratePrefix, "b"); inRound != 0 || onDisk != count {
		t.Errorf("before the commit: %d keys in the round, %d on disk, want 0 and %d", inRound, onDisk, count)
	}
	if value, _ := l.Get([]byte("b00000")); value != nil {
		t.Error("the round still reads a key it dropped")
	}
	l.Commit()

	_ = l.DeletePrefix([]byte("c"))

	for prefix, want := range map[string]int{"a": count, "b": 0, "c": 0, "d": count} {
		if got := left(s.IteratePrefix, prefix); got != want {
			t.Errorf("%d keys left under %q, want %d", got, prefix, want)
		}
	}
}
