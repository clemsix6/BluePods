package genesis

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"

	"BluePods/internal/attest"
)

func TestCheckAddress(t *testing.T) {
	longest := strings.Repeat(strings.Repeat("a", 63)+".", 3) + strings.Repeat("a", 61)

	valid := []string{
		"127.0.0.1:9000", "203.0.113.4:1", "[::1]:65535", "example.com:9000",
		"node_1:9000", longest + ":65535",
	}
	invalid := []string{
		"", "127.0.0.1", ":9000", "host:", "host:0", "host:65536", "host:09000", "host:+1",
		"host:quic", "0.0.0.0:9000", "[::]:9000", "[fe80::1%en0]:9000", "::1:9000",
		"[example.com]:9000", "999.1.1.1:9000", "a b:9000", "-a:9000", "a..b:9000",
		"host:9000 ", "quic://host:9000", strings.Repeat("a", 64) + ":9000",
		longest + "a:65535", longest + ":065535",
	}

	if len(longest+":65535") > MaxAddressLength {
		t.Fatalf("longest address has %d bytes, over the protocol limit of %d", len(longest+":65535"), MaxAddressLength)
	}

	for _, address := range valid {
		if err := checkAddress(address); err != nil {
			t.Errorf("%q refused: %v", address, err)
		}
	}

	for _, address := range invalid {
		if err := checkAddress(address); err == nil {
			t.Errorf("%q accepted", address)
		}
	}
}

func TestNewFounder(t *testing.T) {
	key := testKey(0)

	f, err := NewFounder(key, testOwner(0), "127.0.0.1:9000", MinValidatorStake)
	if err != nil {
		t.Fatalf("new founder: %v", err)
	}

	bls, err := attest.DeriveFromED25519(key)
	if err != nil {
		t.Fatalf("derive: %v", err)
	}

	if !bytes.Equal(f.Key[:], key.Public().(ed25519.PublicKey)) || !bytes.Equal(f.BLSKey[:], bls.PublicKeyBytes()) {
		t.Fatal("founder keys differ from the node's")
	}

	if _, err := NewFounder(key, testOwner(0), "127.0.0.1:9000", MinValidatorStake-1); err == nil {
		t.Error("stake below minimum accepted")
	}

	if _, err := NewFounder(key, testOwner(0), ":9000", MinValidatorStake); err == nil {
		t.Error("address without host accepted")
	}

	if _, err := NewFounder(key[:10], testOwner(0), "127.0.0.1:9000", MinValidatorStake); err == nil {
		t.Error("short key accepted")
	}

	if f.Owner != testOwner(0) {
		t.Errorf("owner %x, want the one given", f.Owner)
	}

	var node Hex32
	copy(node[:], key.Public().(ed25519.PublicKey))
	for name, tc := range map[string]struct {
		owner Hex32  // owner is the key named as owner
		says  string // says is what the refusal must say
	}{
		"no owner":              {Hex32{}, "owner key"},
		"the node key as owner": {node, "node key"},
	} {
		if _, err := NewFounder(key, tc.owner, "127.0.0.1:9000", MinValidatorStake); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: err = %v, want a refusal naming the %s", name, err, tc.says)
		}

		entry := f
		entry.Owner = tc.owner
		data, err := json.Marshal(entry)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		if _, err := ParseFounder(data); err == nil || !strings.Contains(err.Error(), tc.says) {
			t.Errorf("%s: entry read with err = %v, want a refusal naming the %s", name, err, tc.says)
		}
	}

	data, err := json.Marshal(f)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}

	if parsed, err := ParseFounder(data); err != nil || parsed != f {
		t.Fatalf("round trip: %v", err)
	}

	repeated := strings.Replace(string(data), `"stake"`, `"stake":1,"stake"`, 1)
	if _, err := ParseFounder([]byte(repeated)); err == nil {
		t.Error("repeated field accepted")
	}
}
