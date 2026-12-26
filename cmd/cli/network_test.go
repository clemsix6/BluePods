package main

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"BluePods/internal/genesis"
)

// founderEntry runs "network founder" for the key at keyPath and stores the
// entry in a file, returning its path.
func founderEntry(t *testing.T, keyPath string) string {
	t.Helper()

	var out bytes.Buffer
	args := []string{"--key", keyPath, "--quic", "127.0.0.1:9000", "--stake", "1000000"}

	if err := cmdNetworkFounder(&env{}, args, &out); err != nil {
		t.Fatalf("network founder: %v", err)
	}

	path := keyPath + ".json"
	if err := os.WriteFile(path, out.Bytes(), 0o600); err != nil {
		t.Fatalf("write entry: %v", err)
	}

	return path
}

func TestNetworkFounderThenNew(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "node.key")
	podPath := filepath.Join(dir, "pod.wasm")

	if err := os.WriteFile(podPath, []byte("pod"), 0o600); err != nil {
		t.Fatalf("write pod: %v", err)
	}

	entry := founderEntry(t, keyPath)

	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("read key: %v", err)
	}
	pubkey := ed25519.PrivateKey(key).Public().(ed25519.PublicKey)

	var out, info bytes.Buffer
	args := []string{
		"--name", "test", "--system-pod", podPath, "--founder", entry,
		"--coin", fmt.Sprintf("%x=500", pubkey),
	}

	if err := cmdNetworkNew(args, &out, &info); err != nil {
		t.Fatalf("network new: %v", err)
	}

	network, err := genesis.ParseNetwork(out.Bytes())
	if err != nil {
		t.Fatalf("output does not load: %v", err)
	}

	if !bytes.Equal(network.Founders[0].Key[:], pubkey) || network.EpochLength != defaultEpochLength {
		t.Fatalf("wrong network: %+v", network)
	}

	if info.String() != fmt.Sprintf("fingerprint: %x\n", network.ID()) {
		t.Fatalf("wrong fingerprint line: %q", info.String())
	}
}

func TestNetworkNewRefusals(t *testing.T) {
	dir := t.TempDir()
	podPath := filepath.Join(dir, "pod.wasm")

	if err := os.WriteFile(podPath, []byte("pod"), 0o600); err != nil {
		t.Fatalf("write pod: %v", err)
	}

	entry := founderEntry(t, filepath.Join(dir, "node.key"))
	base := []string{"--name", "test", "--system-pod", podPath}

	cases := map[string][]string{
		"no founder":            {},
		"founder without coin":  {"--founder", entry},
		"coin without amount":   {"--coin", "ab"},
		"argument left over":    {"--founder", entry, entry},
		"missing founder entry": {"--founder", filepath.Join(dir, "absent.json")},
	}

	for name, extra := range cases {
		var out, info bytes.Buffer

		if err := cmdNetworkNew(append(base, extra...), &out, &info); err == nil || out.Len() != 0 {
			t.Errorf("%s: err = %v, wrote %d bytes", name, err, out.Len())
		}
	}
}

func TestNetworkCommandsNeedNoNode(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "node.key")

	err := run([]string{"--node", "127.0.0.1:1", "network", "founder", "--key", keyPath, "--quic", "127.0.0.1:9000", "--stake", "1000000"})
	if err != nil {
		t.Fatalf("network founder: %v", err)
	}
}
