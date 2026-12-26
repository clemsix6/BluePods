package validation

import (
	"crypto/ed25519"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
	"BluePods/test/fuzzguard"
)

// fuzzTx builds a raw transaction with room for the hash and signature resign
// fills in. One that names no function calls no pod: it carries declared operations.
func fuzzTx(sender ed25519.PublicKey, function string, args, deleted []byte, replication []uint16, refs []genesis.ObjectRefData, ops []genesis.DeclaredOp) []byte {
	var pod [32]byte
	if function != "" {
		pod[0] = 0x01
	}

	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableSponsored(builder, sender, pod, function, args, replication,
		1000, make([]byte, 32), [32]byte{}, make([]byte, ed25519.SignatureSize), refs, refs[:0],
		genesis.Sponsorship{}, nil, deleted, ops))

	return builder.FinishedBytes()
}

// resign makes a transaction authentic for its own content, as any client can. It
// reports whether the result is still well formed: in a buffer whose fields share
// bytes, writing one of them can break another.
func resign(data []byte, key ed25519.PrivateKey) bool {
	if VerifyTx(data) != nil {
		return false
	}

	tx := types.GetRootAsTransaction(data, 0)
	sender, hashField, signature := tx.SenderBytes(), tx.HashBytes(), tx.SignatureBytes()

	copy(sender, key.Public().(ed25519.PublicKey))
	if VerifyTx(data) != nil {
		return false
	}

	hash := blake3.Sum256(rebuildUnsignedTx(tx))
	copy(hashField, hash[:])
	copy(signature, ed25519.Sign(key, hash[:]))

	return VerifyTx(data) == nil
}

// FuzzValidateTx checks a client's raw transaction. Ingress recovers from a
// malformed buffer, so what matters is what it lets through: an accepted
// transaction must survive being wrapped and read again, outside any recover. Each
// input is tried as it is, then signed.
func FuzzValidateTx(f *testing.F) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	pub := key.Public().(ed25519.PublicKey)
	refs := []genesis.ObjectRefData{{ID: [32]byte{0x02}, Version: 1}, {Domain: "name"}}
	op := genesis.DeclaredOp{Kind: 2, ObjectID: make([]byte, 32), Name: "name", TermEpochs: 1}

	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})
	for _, seed := range [][]byte{
		fuzzTx(pub, "split", []byte{1, 2, 3}, nil, []uint16{0, 5}, refs, nil),
		fuzzTx(pub, "delete", nil, make([]byte, 32), nil, refs, nil),
		fuzzTx(pub, "", nil, nil, nil, refs, []genesis.DeclaredOp{op}),
	} {
		if signed := append([]byte{}, seed...); !resign(signed, key) || ValidateTx(signed) != nil {
			f.Fatal("a genuine transaction is refused, so nothing past the first check is exercised")
		}
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { admit(data) })

		signed := append([]byte{}, data...)
		if resign(signed, key) {
			fuzzguard.Bounded(t, data, func() { admit(signed) })
		}
	})
}

// admit validates a raw transaction, then reads an accepted one the way the node does
// once it is wrapped.
func admit(data []byte) {
	if ValidateTx(data) != nil {
		return
	}

	atx := types.GetRootAsAttestedTransaction(genesis.WrapInATX(data), 0)
	rebuildUnsignedTx(atx.Transaction(nil))
}
