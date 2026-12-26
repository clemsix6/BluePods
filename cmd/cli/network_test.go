package main

import (
	"bytes"
	"crypto/ed25519"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"BluePods/internal/genesis"
)

// ownerHex is the owner public key the founder entries of these tests name.
var ownerHex = strings.Repeat("ab", 32)

// founderEntry runs "network founder" for the key at keyPath and stores the
// entry in a file, returning its path.
func founderEntry(t *testing.T, keyPath string) string {
	t.Helper()

	var out bytes.Buffer
	args := []string{"--key", keyPath, "--owner", ownerHex, "--quic", "127.0.0.1:9000", "--stake", "1000000"}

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
		"--coin", ownerHex + "=500",
	}

	if err := cmdNetworkNew(args, &out, &info); err != nil {
		t.Fatalf("network new: %v", err)
	}

	network, err := genesis.ParseNetwork(out.Bytes())
	if err != nil {
		t.Fatalf("output does not load: %v", err)
	}

	if !bytes.Equal(network.Founders[0].Key[:], pubkey) || fmt.Sprintf("%x", network.Founders[0].Owner) != ownerHex || network.EpochLength != defaultEpochLength {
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
		"owner without coin":    {"--founder", entry},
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

	err := run([]string{"--node", "127.0.0.1:1", "network", "founder", "--key", keyPath, "--owner", ownerHex, "--quic", "127.0.0.1:9000", "--stake", "1000000"})
	if err != nil {
		t.Fatalf("network founder: %v", err)
	}
}

func TestNetworkFounderRefusals(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "node.key")
	key, err := loadOrGenerateKey(keyPath)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	for name, tc := range map[string]struct {
		owner []string // owner holds the --owner arguments
		says  string   // says is what the refusal must say
	}{
		"no owner":              {nil, "--owner"},
		"the node key as owner": {[]string{"--owner", fmt.Sprintf("%x", key.Public())}, "node key"},
		"a truncated owner":     {[]string{"--owner", ownerHex[2:]}, "--owner"},
	} {
		var out bytes.Buffer
		args := append([]string{"--key", keyPath, "--quic", "127.0.0.1:9000", "--stake", "1000000"}, tc.owner...)

		err := cmdNetworkFounder(&env{}, args, &out)
		if err == nil || !strings.Contains(err.Error(), tc.says) || out.Len() != 0 {
			t.Errorf("%s: err = %v, wrote %d bytes, want a refusal saying %q", name, err, out.Len(), tc.says)
		}
	}
}

func TestPubkey(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "owner.key")

	var first, again bytes.Buffer
	if err := cmdPubkey(&env{keyPath: keyPath}, nil, &first); err != nil {
		t.Fatalf("pubkey: %v", err)
	}

	key, err := os.ReadFile(keyPath)
	if err != nil {
		t.Fatalf("the missing key file was not created: %v", err)
	}
	if want := fmt.Sprintf("%x\n", ed25519.PrivateKey(key).Public()); first.String() != want {
		t.Fatalf("printed %q, want the key of the file %q", first.String(), want)
	}

	if err := cmdPubkey(&env{keyPath: keyPath}, nil, &again); err != nil || again.String() != first.String() {
		t.Fatalf("second run printed %q with %v, want %q", again.String(), err, first.String())
	}

	var out bytes.Buffer
	if err := cmdPubkey(&env{}, nil, &out); err == nil || !strings.Contains(err.Error(), "--key") || out.Len() != 0 {
		t.Errorf("without --key: err = %v, wrote %d bytes", err, out.Len())
	}
	if err := cmdPubkey(&env{keyPath: keyPath}, []string{"extra"}, &out); err == nil || out.Len() != 0 {
		t.Errorf("with an argument: err = %v, wrote %d bytes", err, out.Len())
	}

	if err := run([]string{"--node", "127.0.0.1:1", "--key", keyPath, "pubkey"}); err != nil {
		t.Errorf("pubkey needs a node: %v", err)
	}
}

// newNetworkArgs returns the arguments of "network new" for a network of one founder.
func newNetworkArgs(t *testing.T) []string {
	t.Helper()

	dir := t.TempDir()
	podPath := filepath.Join(dir, "pod.wasm")
	if err := os.WriteFile(podPath, []byte("pod"), 0o600); err != nil {
		t.Fatalf("write pod: %v", err)
	}

	return []string{
		"--name", "test", "--system-pod", podPath,
		"--founder", founderEntry(t, filepath.Join(dir, "node.key")), "--coin", ownerHex + "=500",
	}
}

// newNetwork runs "network new" and reads back the file it wrote.
func newNetwork(t *testing.T, args []string) *genesis.Network {
	t.Helper()

	var out, info bytes.Buffer
	if err := cmdNetworkNew(args, &out, &info); err != nil {
		t.Fatalf("network new: %v", err)
	}

	network, err := genesis.ParseNetwork(out.Bytes())
	if err != nil {
		t.Fatalf("output does not load: %v", err)
	}

	return network
}

func TestNetworkNewBirthDate(t *testing.T) {
	args := newNetworkArgs(t)

	for date, want := range map[string]uint64{
		"2027-03-01T12:30:00Z":          1803904200000,
		"2027-03-01T14:30:00+02:00":     1803904200000,
		"2027-03-01T12:30:00.250-00:00": 1803904200250,
	} {
		if got := newNetwork(t, append(args, "--born-at", date)).BornAt; got != want {
			t.Errorf("%s: born_at = %d, want %d", date, got, want)
		}
	}

	before := uint64(time.Now().UnixMilli())
	got := newNetwork(t, args).BornAt
	if after := uint64(time.Now().UnixMilli()); got < before || got > after {
		t.Errorf("born_at = %d, want the clock of the machine, between %d and %d", got, before, after)
	}
}

func TestNetworkNewRefusesABirthDate(t *testing.T) {
	args := newNetworkArgs(t)

	for _, date := range []string{
		"", "tomorrow", "1803904200", "2027-03-01", "2027-03-01T12:30:00",
		"1969-12-31T23:59:59Z", "1969-12-31T23:59:59.9999Z", "1970-01-01T00:00:00Z",
	} {
		var out, info bytes.Buffer

		if err := cmdNetworkNew(append(args, "--born-at", date), &out, &info); err == nil || out.Len() != 0 {
			t.Errorf("%q: err = %v, wrote %d bytes", date, err, out.Len())
		}
	}
}
