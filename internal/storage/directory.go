package storage

import (
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/zeebo/blake3"
)

const (
	// storageName is the part of a data directory that holds the storage itself.
	storageName = "db"

	// formatName is the file of a data directory that says which layout wrote it.
	formatName = "format"
)

// layout describes every kind of entry a node stores. A test compares it with what a
// node really writes, so a change of either cannot go unnoticed.
//
//go:embed layout.txt
var layout []byte

// ErrOtherFormat refuses a data directory written by a version of the node that stored
// things differently. Read anyway, its entries would be misread or skipped in silence.
var ErrOtherFormat = errors.New("this data directory was written by another version of the node")

// OpenDirectory opens the storage of a data directory, creating both when there is
// nothing there yet. A directory in another format is refused and left as it is.
func OpenDirectory(dir string) (*Storage, error) {
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("create data directory:\n%w", err)
	}

	if err := checkFormat(dir); err != nil {
		return nil, err
	}

	return New(filepath.Join(dir, storageName))
}

// checkFormat compares the format a data directory was written in with the one of this
// node. A directory without a storage is new and takes the format of this node, before
// the storage exists: one with a storage and no format is always from another version.
func checkFormat(dir string) error {
	own, path := format(), filepath.Join(dir, formatName)

	written, err := os.ReadFile(path)
	if err == nil {
		return compareFormat(dir, strings.TrimSpace(string(written)), own)
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("read the format of the data directory:\n%w", err)
	}

	if _, err := os.Stat(filepath.Join(dir, storageName)); err == nil {
		return compareFormat(dir, "none", own)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("look for a storage in the data directory:\n%w", err)
	}

	return writeFormat(path, own)
}

// compareFormat refuses a directory whose format is not this node's, and says what the
// operator can do about it.
func compareFormat(dir, written, own string) error {
	if written == own {
		return nil
	}

	return fmt.Errorf("%w: %s has format %s, this node reads %s. Run the version that wrote it, or start with an empty directory",
		ErrOtherFormat, dir, written, own)
}

// writeFormat puts the format in place whole, and on disk, or not at all.
func writeFormat(path, own string) error {
	draft, err := os.CreateTemp(filepath.Dir(path), formatName+"-*")
	if err != nil {
		return fmt.Errorf("write the format of the data directory:\n%w", err)
	}

	_, err = draft.WriteString(own + "\n")
	if err := errors.Join(err, draft.Sync(), draft.Close()); err != nil {
		return fmt.Errorf("write the format of the data directory:\n%w", err)
	}

	if err := os.Rename(draft.Name(), path); err != nil {
		return fmt.Errorf("write the format of the data directory:\n%w", err)
	}

	return nil
}

// format names the layout of this node: the start of the hash of its description. Two
// changes made apart and merged together give a third name, which a number raised by
// hand on each side would not.
func format() string {
	sum := blake3.Sum256(layout)

	return hex.EncodeToString(sum[:8])
}
