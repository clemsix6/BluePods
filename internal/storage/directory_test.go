package storage

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// openAndClose opens a data directory, stores one entry when it can, and closes it.
func openAndClose(t *testing.T, dir string) error {
	t.Helper()

	db, err := OpenDirectory(dir)
	if err != nil {
		return err
	}

	if err := db.Set([]byte("m:test"), []byte{1}); err != nil {
		t.Fatalf("store an entry: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close storage: %v", err)
	}

	return nil
}

// TestOpenDirectory_KeepsItsFormat opens a directory that does not exist, then the
// same one again.
func TestOpenDirectory_KeepsItsFormat(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "a", "b")

	for _, attempt := range []string{"new directory", "second start"} {
		if err := openAndClose(t, dir); err != nil {
			t.Fatalf("%s: %v", attempt, err)
		}
	}
}

// TestOpenDirectory_AfterACrashAtCreation starts over a directory where only the format
// was written before the node was killed.
func TestOpenDirectory_AfterACrashAtCreation(t *testing.T) {
	dir := t.TempDir()
	if err := checkFormat(dir); err != nil {
		t.Fatalf("take a new directory: %v", err)
	}

	if err := openAndClose(t, dir); err != nil {
		t.Fatalf("start after the crash: %v", err)
	}
}

// TestOpenDirectory_TakesADirectoryThatStoresNothing opens directories that hold no entry
// yet: a mount point made beforehand, and one whose storage was emptied by an operator.
func TestOpenDirectory_TakesADirectoryThatStoresNothing(t *testing.T) {
	cases := map[string]func(dir string) error{
		"empty storage":           func(dir string) error { return os.Mkdir(filepath.Join(dir, storageName), 0755) },
		"another format, no data": func(dir string) error { return os.WriteFile(filepath.Join(dir, formatName), []byte("other\n"), 0644) },
		"a log and nothing else":  func(dir string) error { return os.WriteFile(filepath.Join(dir, "node.log"), []byte("x"), 0644) },
	}

	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := prepare(dir); err != nil {
				t.Fatalf("prepare the directory: %v", err)
			}

			for _, attempt := range []string{"first start", "second start"} {
				if err := openAndClose(t, dir); err != nil {
					t.Fatalf("%s: %v", attempt, err)
				}
			}
		})
	}
}

// TestOpenDirectory_RefusesAnotherFormat opens directories written by other versions:
// one that left no format, and one that left its own. The refusal says where the
// directory is, and touches nothing.
func TestOpenDirectory_RefusesAnotherFormat(t *testing.T) {
	cases := map[string]func(format string) error{
		"no format":      os.Remove,
		"another format": func(path string) error { return os.WriteFile(path, []byte("0123456789abcdef\n"), 0644) },
		"empty format":   func(path string) error { return os.WriteFile(path, nil, 0644) },
	}

	for name, age := range cases {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := openAndClose(t, dir); err != nil {
				t.Fatalf("create the directory: %v", err)
			}
			if err := age(filepath.Join(dir, formatName)); err != nil {
				t.Fatalf("change the format: %v", err)
			}
			before := listFiles(t, dir)

			err := openAndClose(t, dir)
			if !errors.Is(err, ErrOtherFormat) {
				t.Fatalf("opened with error %v, want %v", err, ErrOtherFormat)
			}
			if !strings.Contains(err.Error(), dir) {
				t.Errorf("the refusal does not name the directory: %v", err)
			}
			if after := listFiles(t, dir); after != before {
				t.Errorf("the refusal changed the directory:\nbefore %s\nafter  %s", before, after)
			}
		})
	}
}

// listFiles names every file under dir.
func listFiles(t *testing.T, dir string) string {
	t.Helper()

	var names []string
	err := filepath.WalkDir(dir, func(path string, _ os.DirEntry, err error) error {
		names = append(names, path)
		return err
	})
	if err != nil {
		t.Fatalf("list %s: %v", dir, err)
	}

	return strings.Join(names, " ")
}
