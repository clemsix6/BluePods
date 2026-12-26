package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadNetworkFlag(t *testing.T) {
	cfg := &Config{}

	if err := cfg.loadNetwork(""); err == nil || !strings.Contains(err.Error(), "--network") {
		t.Fatalf("no file: err = %v, want a refusal naming the flag", err)
	}

	path := filepath.Join(t.TempDir(), "network.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := cfg.loadNetwork(path); err == nil || cfg.Network != nil {
		t.Fatal("invalid file accepted")
	}
}
