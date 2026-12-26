//go:build js

package attest

import "BluePods/internal/attest/purebls"

// VerifyAggregated verifies an aggregated signature against a message and multiple public keys.
func VerifyAggregated(signature, message []byte, publicKeys [][]byte) bool {
	return purebls.VerifyAggregated(signature, message, blsDST, publicKeys)
}

// VerifyKeyPossession checks a proof of possession of blsPublicKey by identity.
// It returns false for a malformed proof or key, for a proof over a different
// key or identity, and for a signature produced under any other domain tag.
func VerifyKeyPossession(proof []byte, identity [32]byte, blsPublicKey []byte) bool {
	message := possessionMessage(identity, blsPublicKey)

	return purebls.VerifyAggregated(proof, message, blsPoPDST, [][]byte{blsPublicKey})
}
