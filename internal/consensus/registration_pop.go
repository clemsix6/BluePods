package consensus

import (
	"BluePods/internal/attest"
	"BluePods/internal/types"
)

// reasonBLSPoPInvalid is the tx.committed reason for a register_validator
// transaction that does not prove possession of a BLS public key.
const reasonBLSPoPInvalid = "bls_pop_invalid"

// reasonMalformedArgs is the tx.committed reason for a register_validator
// transaction whose args do not decode as a registration's, whose address is
// empty or too long, or which does not declare the one singleton it creates.
const reasonMalformedArgs = "malformed_args"

// reasonValidatorLeaving is the tx.committed reason for a register_validator
// transaction sent by a validator whose departure is under way. The departure would
// complete all the same, so accepting the registration would announce a member the
// next boundary forgets.
const reasonValidatorLeaving = "validator_leaving"

// createsOneSingleton reports whether a transaction declares the creation of one
// singleton and nothing else, which is what a registration creates. The pod fails on
// any other declaration, after the sender has joined the validator set.
func createsOneSingleton(tx *types.Transaction) bool {
	return tx.CreatedObjectsReplicationLength() == 1 && tx.CreatedObjectsReplication(0) == 0
}

// verifiedRegistrationBLSKey returns the BLS public key a register_validator
// transaction may be credited with, and false when the registration must be
// refused outright.
//
// Object attestations are verified as one aggregated signature over one message,
// which is only sound while every aggregated public key is one its holder can
// prove it owns. A registrant free to pick any 48 bytes can register
// pk_rogue = pk_attacker - sum(pk_honest) and then produce, single-handedly, an
// aggregate that verifies against the quorum's aggregated key as if every honest
// holder had signed. The proof of possession closes that: it is a signature over
// the sender and the key under a domain tag of its own
// (attest.VerifyKeyPossession), which only the holder of the secret behind the
// key can produce, which no attestation signature can stand in for, and which a
// key derived from other members' keys cannot have at all.
//
// A registration without a key is refused like any other: a validator that cannot
// sign attestations would still be elected to hold objects, and count in their
// quorum. A second registration, to designate a reward coin for instance, carries
// the key and its proof again.
//
// The check reads committed transaction bytes and the sender only, so every node
// reaches the same verdict on the same registration.
func verifiedRegistrationBLSKey(sender Hash, blsPubkey, pop []byte) ([48]byte, bool) {
	var key [48]byte

	if !attest.VerifyKeyPossession(pop, sender, blsPubkey) {
		return key, false
	}

	copy(key[:], blsPubkey)

	return key, true
}
