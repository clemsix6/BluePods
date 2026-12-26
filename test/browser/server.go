package browser

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	// buildDirectory holds the library built for the tests, seen from this package.
	buildDirectory = "../../build/browsers"

	// vectorsPath holds the recorded signatures, which the sample page verifies.
	vectorsPath = "../../internal/attest/testdata/vectors.json"

	// pagesDirectory holds the test pages.
	pagesDirectory = "pages"

	// reportBuffer is how many reports wait for the test to read them.
	reportBuffer = 256
)

// Report is one line a page sends back.
type Report struct {
	Browser string `json:"browser"` // Browser is the name the test gave in the address
	Check   string `json:"check"`   // Check names what was checked, "done" for the last one
	Error   string `json:"error"`   // Error is empty when the check passed
	Note    string `json:"note"`    // Note carries what the check measured
}

// signatureQuestion is what a page asks Go about a signature, all in hexadecimal.
type signatureQuestion struct {
	PublicKey string `json:"publicKey"` // PublicKey is the key the signature is checked against
	Message   string `json:"message"`   // Message is what was signed
	Signature string `json:"signature"` // Signature is what the page got
	Secret    string `json:"secret"`    // Secret is the seed of the key, when the page has it
}

// signatureVerdict is what Go makes of it.
type signatureVerdict struct {
	Valid bool `json:"valid"` // Valid reports whether ed25519.Verify accepts the signature
	Same  bool `json:"same"`  // Same reports whether ed25519.Sign gives the same bytes from the secret
}

// Serve serves the tagged build and the pages, and returns the address and what the pages
// report. It also answers the pages that ask what Go makes of a signature.
func Serve(t *testing.T) (base string, reports <-chan Report) {
	t.Helper()

	if _, err := os.Stat(filepath.Join(buildDirectory, "bluepods.wasm")); err != nil {
		t.Fatalf("the library is not built, run just browsers-build: %v", err)
	}

	received := make(chan Report, reportBuffer)

	mux := http.NewServeMux()
	mux.Handle("GET /bluepods/", http.StripPrefix("/bluepods/", http.FileServer(http.Dir(buildDirectory))))
	mux.Handle("GET /", http.FileServer(http.Dir(pagesDirectory)))
	mux.HandleFunc("GET /vectors.json", func(w http.ResponseWriter, r *http.Request) {
		http.ServeFile(w, r, vectorsPath)
	})
	mux.HandleFunc("POST /report", receive(received))
	mux.HandleFunc("POST /signature", judge)

	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	// A page is in a secure context at localhost, which WebCrypto asks for.
	return strings.Replace(server.URL, "127.0.0.1", "localhost", 1), received
}

// receive passes what pages report on to the test.
func receive(reports chan<- Report) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var report Report
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		reports <- report
	}
}

// judge says whether a signature verifies, and whether Go signs the same from the secret.
func judge(w http.ResponseWriter, r *http.Request) {
	var question signatureQuestion
	if err := json.NewDecoder(r.Body).Decode(&question); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	publicKey, message, signature := unhex(question.PublicKey), unhex(question.Message), unhex(question.Signature)
	verdict := signatureVerdict{
		Valid: len(publicKey) == ed25519.PublicKeySize && ed25519.Verify(publicKey, message, signature),
	}

	if seed := unhex(question.Secret); len(seed) == ed25519.SeedSize {
		verdict.Same = bytes.Equal(ed25519.Sign(ed25519.NewKeyFromSeed(seed), message), signature)
	}

	w.Header().Set("Content-Type", "application/json")

	if err := json.NewEncoder(w).Encode(verdict); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

// unhex reads hexadecimal, and gives nothing for what is not.
func unhex(text string) []byte {
	raw, err := hex.DecodeString(text)
	if err != nil {
		return nil
	}

	return raw
}
