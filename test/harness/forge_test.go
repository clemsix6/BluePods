package harness

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/storage"
)

// TestForge hands forged vertices to the real ingress. They must be stored, parents and
// all: a form the node refuses would make every lying scenario pass without its lie ever
// being judged.
func TestForge(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	dag := newForgeTarget(t, key)

	first := forge(key, vertexContent{timestamp: 1})
	if !dag.AddVertex(first.Data) {
		t.Fatal("a forged vertex without parents was not stored")
	}

	second := forge(key, vertexContent{round: 1, timestamp: 2, parents: []Link{first.Link}})
	if !dag.AddVertex(second.Data) {
		t.Fatal("a forged vertex naming a stored parent was not stored")
	}

	heavy := forge(key, vertexContent{round: 1, timestamp: 4, parents: []Link{first.Link}, filler: make([]byte, 1<<20)})
	if len(heavy.Data) < 1<<20 {
		t.Errorf("a vertex filled with %d bytes weighs %d", 1<<20, len(heavy.Data))
	}
	if !dag.AddVertex(heavy.Data) {
		t.Error("a forged vertex carrying a transaction was not stored")
	}

	twin := forge(key, vertexContent{round: 1, timestamp: 3, parents: []Link{first.Link}})
	if twin.Hash == second.Hash {
		t.Error("two vertices of one round share an identity")
	}
}

// newForgeTarget builds a DAG whose only validator owns key.
func newForgeTarget(t *testing.T, key ed25519.PrivateKey) *consensus.DAG {
	t.Helper()

	db, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	_, own, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	validators := consensus.NewValidatorSet(nil)
	validators.AddWithStake(consensus.Hash(key.Public().(ed25519.PublicKey)), "", [48]byte{}, 1, 0, false)

	dag := consensus.New(db, validators, nil, consensus.Hash{}, 0, own, nil)
	t.Cleanup(dag.Close)

	return dag
}
