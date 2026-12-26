package attest

import (
	"testing"

	"BluePods/test/fuzzguard"
)

// FuzzAttestationMessages checks everything an attestation exchange decodes, and
// the signature checks that run on whatever bytes a peer called a signature, a key
// or a proof of possession.
func FuzzAttestationMessages(f *testing.F) {
	key, err := GenerateBLSKeyFromSeed(make([]byte, 32))
	if err != nil {
		f.Fatalf("derive BLS key: %v", err)
	}

	message := []byte("message")
	signature := key.Sign(message)

	f.Add([]byte{})
	f.Add(EncodeRequest(&AttestationRequest{ObjectID: [32]byte{0x01}, Version: 2}))
	f.Add(EncodePositiveResponse(&PositiveResponse{Signature: signature}))
	f.Add(EncodeNegativeResponse(&NegativeResponse{Reason: 1}))
	f.Add(signature)
	f.Add(key.PublicKeyBytes())
	f.Add(make([]byte, 96))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			_, _ = DecodeRequest(data)
			_, _ = DecodePositiveResponse(data)
			_, _ = DecodeNegativeResponse(data)
			_, _ = GetMessageType(data)
			IsAttestationRequest(data)
			ParseSignerBitmap(data)

			Verify(data, message, key.PublicKeyBytes())
			Verify(signature, message, data)
			VerifyAggregated(data, message, [][]byte{key.PublicKeyBytes(), data})
			VerifyKeyPossession(data, [32]byte{}, key.PublicKeyBytes())
			VerifyKeyPossession(signature, [32]byte{}, data)
			_, _ = AggregateSignatures([][]byte{signature, data})
		})
	})
}
