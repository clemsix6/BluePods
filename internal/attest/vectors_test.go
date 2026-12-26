package attest

import (
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"testing"
)

// vectorsFile holds signatures and proofs with the verdict of the node's library. It is
// embedded because the browser build has no disk, and written by package purebls.
//
//go:embed testdata/vectors.json
var vectorsFile []byte

// vector is one recorded verdict, its bytes in hexadecimal.
type vector struct {
	Name      string   `json:"name"`      // Name says what the case is about
	Signature string   `json:"signature"` // Signature is an aggregate, or a proof of possession
	Message   string   `json:"message"`   // Message is what the aggregate covers
	Identity  string   `json:"identity"`  // Identity is set for a proof of possession
	Keys      []string `json:"keys"`      // Keys are the signers, or the one claimed key
	Valid     bool     `json:"valid"`     // Valid is the verdict of the node's library
}

// TestVectors checks that the library this build uses gives the recorded verdicts. As
// WebAssembly, it is what exercises the pure library.
func TestVectors(t *testing.T) {
	var vectors []vector
	if err := json.Unmarshal(vectorsFile, &vectors); err != nil {
		t.Fatalf("read the vectors: %v", err)
	}

	accepted := 0

	for _, v := range vectors {
		if got := v.verdict(t); got != v.Valid {
			t.Errorf("%s: verdict %v, want %v", v.Name, got, v.Valid)
		}

		if v.Valid {
			accepted++
		}
	}

	if accepted == 0 || accepted == len(vectors) {
		t.Errorf("%d vectors accepted of %d: both verdicts must be there", accepted, len(vectors))
	}
}

// verdict asks this build's library about the vector.
func (v vector) verdict(t *testing.T) bool {
	t.Helper()

	keys := make([][]byte, len(v.Keys))
	for i, key := range v.Keys {
		keys[i] = fromHex(t, key)
	}

	signature := fromHex(t, v.Signature)

	if v.Identity != "" {
		return VerifyKeyPossession(signature, [32]byte(fromHex(t, v.Identity)), keys[0])
	}

	return VerifyAggregated(signature, fromHex(t, v.Message), keys)
}

// fromHex reads bytes written in hexadecimal.
func fromHex(t *testing.T, s string) []byte {
	t.Helper()

	raw, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("decode hexadecimal: %v", err)
	}

	return raw
}
