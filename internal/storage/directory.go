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

	"github.com/cockroachdb/pebble/vfs"
	"github.com/zeebo/blake3"
)

const (
	// storageName is the part of a data directory that holds the storage itself.
	storageName = "db"

	// formatName is the file of a data directory that says which layout wrote it.
	formatName = "format"
)

// layout describes every kind of entry a node stores. A test compares it with what a
// node really writes; the file says itself what that test cannot see.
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
// node. A directory that stores nothing takes the format of this node, on disk before the
// storage exists, so a node killed while it creates its directory can start again.
func checkFormat(dir string) error {
	own, path := format(), filepath.Join(dir, formatName)

	stored, err := os.ReadDir(filepath.Join(dir, storageName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("look for a storage in the data directory:\n%w", err)
	}
	if len(stored) == 0 {
		return writeFormat(path, own)
	}

	written, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return compareFormat(dir, "none", own)
	}
	if err != nil {
		return fmt.Errorf("read the format of the data directory:\n%w", err)
	}

	return compareFormat(dir, strings.TrimSpace(string(written)), own)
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
	draft := path + ".new"

	if err := writeSynced(draft, own+"\n"); err != nil {
		return fmt.Errorf("write the format of the data directory:\n%w", err)
	}
	if err := os.Rename(draft, path); err != nil {
		return fmt.Errorf("write the format of the data directory:\n%w", err)
	}

	dir, err := vfs.Default.OpenDir(filepath.Dir(path))
	if err != nil {
		return fmt.Errorf("open the data directory:\n%w", err)
	}
	if err := errors.Join(dir.Sync(), dir.Close()); err != nil {
		return fmt.Errorf("sync the data directory:\n%w", err)
	}

	return nil
}

// writeSynced writes a file and waits until the disk holds it.
func writeSynced(path, content string) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0644)
	if err != nil {
		return err
	}

	_, err = file.WriteString(content)

	return errors.Join(err, file.Sync(), file.Close())
}

// format names the layout of this node: the start of the hash of its description. Two
// changes made apart and merged together give a third name, which a number raised by
// hand on each side would not.
func format() string {
	sum := blake3.Sum256(layout)

	return hex.EncodeToString(sum[:8])
}
