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
// fills in.
func fuzzTx(sender ed25519.PublicKey, function string, args, deleted []byte, replication []uint16, refs []genesis.ObjectRefData, ops []genesis.DeclaredOp) []byte {
	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableSponsored(builder, sender, [32]byte{0x01}, function, args, replication,
		1000, make([]byte, 32), [32]byte{}, make([]byte, ed25519.SignatureSize), refs, refs[:0],
		genesis.Sponsorship{}, nil, deleted, ops))

	return builder.FinishedBytes()
}

// resign makes a transaction authentic for its own content, as any client can. It
// reports whether the buffer is readable enough to be signed.
func resign(data []byte, key ed25519.PrivateKey) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	tx := types.GetRootAsTransaction(data, 0)
	sender, hashField, signature := tx.SenderBytes(), tx.HashBytes(), tx.SignatureBytes()
	copy(sender, key.Public().(ed25519.PublicKey))

	hash := blake3.Sum256(rebuildUnsignedTx(tx))
	copy(hashField, hash[:])
	copy(signature, ed25519.Sign(key, hash[:]))

	return true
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
	f.Add(fuzzTx(pub, "split", []byte{1, 2, 3}, nil, []uint16{0, 5}, refs, nil))
	f.Add(fuzzTx(pub, "delete", nil, make([]byte, 32), nil, refs, nil))
	f.Add(fuzzTx(pub, "", nil, nil, nil, refs, []genesis.DeclaredOp{op}))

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
