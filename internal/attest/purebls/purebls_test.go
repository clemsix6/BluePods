//go:build !js

package purebls_test

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"flag"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"BluePods/internal/attest"
	"BluePods/internal/attest/purebls"
)

// vectorsPath is the file package attest checks in every build, the browser's included.
const vectorsPath = "../testdata/vectors.json"

// updateVectors rewrites that file from the verdicts of the node's library.
var updateVectors = flag.Bool("update-vectors", false, "rewrite the BLS vectors")

// TestAgreesWithNodeLibrary checks that what the node's library signs is accepted by both
// libraries, and that both refuse it once a signer, the message or the tag is another.
func TestAgreesWithNodeLibrary(t *testing.T) {
	expectBoth(t, acceptedCases(t), true)
	expectBoth(t, forgedCases(t), false)

	for _, c := range oddCases(t) {
		if node, pure := c.node(), c.pure(); node != pure {
			t.Errorf("%s: the node says %v, the pure library %v", c.name, node, pure)
		}
	}
}

// TestRefusesSameMalformedPoints checks that neither library takes a malformed point, a point
// outside the subgroup, or the infinities that satisfy the pairing equation.
func TestRefusesSameMalformedPoints(t *testing.T) {
	expectBoth(t, malformedCases(t), false)
}

// expectBoth checks that both libraries give the same verdict on every case.
func expectBoth(t *testing.T, cases []check, want bool) {
	t.Helper()

	for _, c := range cases {
		if node, pure := c.node(), c.pure(); node != want || pure != want {
			t.Errorf("%s: the node says %v, the pure library %v, want %v", c.name, node, pure, want)
		}
	}
}

// FuzzAgreesWithNodeLibrary looks for an input the two libraries judge differently. The keys
// are read one after the other from the last argument, so that several can cancel out.
func FuzzAgreesWithNodeLibrary(f *testing.F) {
	for _, c := range slices.Concat(acceptedCases(f), forgedCases(f), malformedCases(f), oddCases(f)) {
		if c.identity == nil {
			f.Add(c.signature, c.message, bytes.Join(c.keys, nil))
		}
	}

	f.Fuzz(func(t *testing.T, signature, message, key []byte) {
		keys := slices.Collect(slices.Chunk(key, attest.BLSPublicKeySize))
		node := attest.VerifyAggregated(signature, message, keys)
		pure := purebls.VerifyAggregated(signature, message, signatureTag, keys)

		if node != pure {
			t.Fatalf("the node says %v, the pure library %v", node, pure)
		}
	})
}

// vector is one case as the file holds it, its bytes in hexadecimal.
type vector struct {
	Name      string   `json:"name"`               // Name says what the case is about
	Signature string   `json:"signature"`          // Signature is an aggregate, or a proof of possession
	Message   string   `json:"message,omitempty"`  // Message is what the aggregate covers
	Identity  string   `json:"identity,omitempty"` // Identity is set for a proof of possession
	Keys      []string `json:"keys"`               // Keys are the signers, or the one claimed key
	Valid     bool     `json:"valid"`              // Valid is the verdict of the node's library
}

// TestVectorsAreCurrent checks that the vectors package attest embeds are the cases of this
// package with the verdicts of the node's library. It writes them when asked to.
func TestVectorsAreCurrent(t *testing.T) {
	var vectors []vector
	for _, c := range slices.Concat(acceptedCases(t), forgedCases(t), malformedCases(t), oddCases(t)) {
		vectors = append(vectors, c.vector())
	}

	want, err := json.MarshalIndent(vectors, "", " ")
	if err != nil {
		t.Fatalf("encode the vectors: %v", err)
	}

	want = append(want, '\n')

	if *updateVectors {
		if err := os.WriteFile(vectorsPath, want, 0o644); err != nil {
			t.Fatalf("write the vectors: %v", err)
		}
	}

	got, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatalf("read the vectors: %v", err)
	}

	if !bytes.Equal(got, want) {
		t.Error("the vectors are not those of the cases: run this test with -update-vectors")
	}
}

// vector returns the case as the file holds it, judged by the node's library.
func (c check) vector() vector {
	v := vector{
		Name:      c.name,
		Signature: hex.EncodeToString(c.signature),
		Message:   hex.EncodeToString(c.message),
		Keys:      []string{},
		Valid:     c.node(),
	}

	if c.identity != nil {
		v.Identity = hex.EncodeToString(c.identity[:])
	}

	for _, key := range c.keys {
		v.Keys = append(v.Keys, hex.EncodeToString(key))
	}

	return v
}

// TestNodeDoesNotCarryPureBLS checks that the node's program keeps one BLS library, the one
// in C.
func TestNodeDoesNotCarryPureBLS(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "BluePods/cmd/node").Output()
	if err != nil {
		t.Fatalf("list what the node is made of: %v", err)
	}

	deps := string(out)
	if !strings.Contains(deps, "supranational/blst") {
		t.Fatal("the list does not name the library in C, so it proves nothing")
	}

	if strings.Contains(deps, "cloudflare/circl") {
		t.Error("the node carries the pure library")
	}
}
