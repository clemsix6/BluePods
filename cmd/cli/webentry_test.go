package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"BluePods/internal/web"
)

func TestWebEntry(t *testing.T) {
	now := time.Date(2027, time.March, 1, 0, 0, 0, 0, time.UTC)
	missing := filepath.Join(t.TempDir(), "node.key")

	err := writeWebEntry(&bytes.Buffer{}, missing, []string{"node.example:4433"}, now)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a missing key file gives %v, want it reported as missing", err)
	}

	if _, err := os.Stat(missing); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the key file was created")
	}

	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	path := filepath.Join(t.TempDir(), "node.key")
	if err := os.WriteFile(path, key, 0o600); err != nil {
		t.Fatalf("write the key: %v", err)
	}

	for _, address := range []string{"", ":4433", "0.0.0.0:4433", "[::]:4433", "node.example", "node.example:0", "node.example:web"} {
		var out bytes.Buffer

		err := writeWebEntry(&out, path, []string{address}, now)
		if err == nil || !strings.Contains(err.Error(), "node.example.org:4433") || out.Len() != 0 {
			t.Errorf("address %q: error %v, output %q; want a refusal that says what to write", address, err, out.String())
		}
	}

	var out bytes.Buffer
	if err := writeWebEntry(&out, path, []string{"[2001:db8::1]:4433"}, now); err != nil {
		t.Fatalf("web-entry: %v", err)
	}

	var printed web.Record
	if err := json.Unmarshal(out.Bytes(), &printed); err != nil {
		t.Fatalf("parse the printed record: %v", err)
	}

	want, err := web.NewRecord(key, "[2001:db8::1]:4433", now)
	if err != nil || !reflect.DeepEqual(printed, want) {
		t.Errorf("the printed record is not that of the node: %v", err)
	}
}
