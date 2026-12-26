package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"BluePods/internal/storage"
)

// TestNewNode_RefusesAnOldDataDirectory starts a node over a directory that a version
// without a format left behind. It must not start, and its journal must say why.
func TestNewNode_RefusesAnOldDataDirectory(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatalf("create the old storage: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close the old storage: %v", err)
	}
	logs := captureLogs(t)

	if _, err := NewNode(&Config{DataPath: dir, LogMode: true}); !errors.Is(err, storage.ErrOtherFormat) {
		t.Fatalf("NewNode returned %v, want %v", err, storage.ErrOtherFormat)
	}

	if out := logs.String(); !strings.Contains(out, `"event":"node.stopping"`) || !strings.Contains(out, `"reason":"data_format"`) {
		t.Errorf("the journal does not say why the node stops:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(dir, "format")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the refusal gave the old directory a format: %v", err)
	}
}
