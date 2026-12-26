package aggregation

import (
	"testing"

	"BluePods/internal/types"
	"BluePods/internal/validators"
	"BluePods/test/fuzzguard"
)

// opensEveryField reports whether every field the proof check reads can be read,
// the guarantee a vertex's body hash already gave for a committed transaction.
func opensEveryField(data []byte) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()

	atx := types.GetRootAsAttestedTransaction(data, 0)
	atx.AttestationEpoch()

	var object types.Object
	for i := range atx.ObjectsLength() {
		atx.Objects(&object, i)
		_, _, _, _, _ = object.IdBytes(), object.OwnerBytes(), object.ContentBytes(), object.Version(), object.Replication()
	}

	var proof types.QuorumProof
	for i := range atx.ProofsLength() {
		atx.Proofs(&proof, i)
		_, _, _ = proof.ObjectIdBytes(), proof.BlsSignatureBytes(), proof.SignerBitmapBytes()
	}

	return true
}

// FuzzVerifyQuorumProofs checks the proof verification every node runs at commit on
// objects, bitmaps and signatures chosen by whoever built the transaction.
func FuzzVerifyQuorumProofs(f *testing.F) {
	vs, atx := buildVerifierFixture(f, 0)
	verifier := NewATXVerifier(EpochResolver{
		HoldersForEpoch:     func(uint64) (*validators.ValidatorSet, bool) { return vs, true },
		CommitEpochForRound: func(uint64) uint64 { return 0 },
	})

	object := [32]byte{0x42}
	content := buildTestObject(object, 65535)

	f.Add(atx)
	f.Add(buildATXWithProof(object, content, nil, nil, 0))
	f.Add(buildATXWithProof(object, content, make([]byte, 96), []byte{0xFF, 0xFF, 0xFF, 0xFF}, 0))
	f.Add(buildATXWithProof(object, content, []byte{0x01}, []byte{0x0F}, 0))

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 8 || !opensEveryField(data) {
			return
		}

		fuzzguard.Bounded(t, data, func() {
			_ = verifier.Verify(types.GetRootAsAttestedTransaction(data, 0), 1)
		})
	})
}
