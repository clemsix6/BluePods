package validation

import (
	"crypto/ed25519"
	"encoding/binary"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// signedTx builds a transaction that carries nothing but who signs it.
func signedTx(sender, feePayer []byte) *types.Transaction {
	builder := flatbuffers.NewBuilder(256)
	senderVec, payerVec := builder.CreateByteVector(sender), builder.CreateByteVector(feePayer)

	types.TransactionStart(builder)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddFeePayer(builder, payerVec)
	builder.Finish(types.TransactionEnd(builder))

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}

// TestValidateShape_SmallOrderKeys shows, for every key of the table under both
// signs, that a signature made without a secret verifies, then that a transaction it
// sends or sponsors is refused.
func TestValidateShape_SmallOrderKeys(t *testing.T) {
	honest, _, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateShape(signedTx(honest, honest)); err != nil {
		t.Fatalf("an honest key is refused: %v", err)
	}

	for _, y := range smallOrderKeys {
		for _, sign := range []byte{0, signBit} {
			key := y
			key[senderSize-1] |= sign

			if !forgeable(key[:]) {
				t.Errorf("%x: no constant signature verifies, it has no place in the table", key)
			}
			if ValidateShape(signedTx(key[:], nil)) == nil {
				t.Errorf("%x: accepted as a sender", key)
			}
			if ValidateShape(signedTx(honest, key[:])) == nil {
				t.Errorf("%x: accepted as a sponsor", key)
			}
		}
	}
}

// TestValidateShape_NeighboursOfSmallOrderKeys checks the rule stops at the table: a
// key one bit away from an entry still sends transactions.
func TestValidateShape_NeighboursOfSmallOrderKeys(t *testing.T) {
	for _, y := range smallOrderKeys {
		near := y
		near[senderSize/2] ^= 1

		if err := ValidateShape(signedTx(near[:], nil)); err != nil {
			t.Errorf("%x: %v", near, err)
		}
	}
}

// forgeable reports whether the signature made of the neutral point and a zero scalar
// verifies under key for one of a few messages, which takes no secret at all.
func forgeable(key []byte) bool {
	constant := append([]byte{1}, make([]byte, ed25519.SignatureSize-1)...)

	for i := range uint32(500) {
		if ed25519.Verify(key, binary.BigEndian.AppendUint32(nil, i), constant) {
			return true
		}
	}

	return false
}
