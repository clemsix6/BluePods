package index

import (
	"encoding/binary"
	"testing"

	"BluePods/test/fuzzguard"
)

// FuzzProvedAnswers checks the leaves and proofs a client reads from a node it does
// not trust: that is the whole point of a proof.
func FuzzProvedAnswers(f *testing.F) {
	f.Add([]byte{})
	f.Add(make([]byte, 200))
	f.Add(binary.BigEndian.AppendUint32(nil, 1<<31))
	f.Add(Proof{Siblings: make([][32]byte, 3), Leaf: make([]byte, 64)}.Serialize())
	f.Add(encodeDomainLeaf(DomainLeaf{Name: "name", ExpiryEpoch: 1}))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			DecodeDomainLeaf(data)
			DecodeParentLeaf(data)
			DecodeValidatorLeaf(data)

			if proof, err := DeserializeProof(data); err == nil {
				Verify([32]byte{}, []byte("key"), nil, proof)
				Verify([32]byte{}, []byte("key"), data, proof)
			}
		})
	})
}
