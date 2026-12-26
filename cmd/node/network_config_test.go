package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadNetworkFlag(t *testing.T) {
	cfg := &Config{}

	if err := cfg.loadNetwork(""); err != nil || cfg.Network != nil {
		t.Fatalf("no file: err = %v, network = %v", err, cfg.Network)
	}

	path := filepath.Join(t.TempDir(), "network.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}

	if err := cfg.loadNetwork(path); err == nil || cfg.Network != nil {
		t.Fatal("invalid file accepted")
	}
}
