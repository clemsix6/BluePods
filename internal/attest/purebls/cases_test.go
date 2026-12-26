//go:build !js

package purebls_test

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"

	blst "github.com/supranational/blst/bindings/go"

	"BluePods/internal/attest"
	"BluePods/internal/attest/purebls"
)

var (
	// signatureTag and possessionTag are the ciphersuites of draft-irtf-cfrg-bls-signature
	// that attestations and proofs of possession use. They are written out here so that a
	// change of either in the node fails a test.
	signatureTag  = []byte("BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_NUL_")
	possessionTag = []byte("BLS_POP_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_")

	// signerCounts are the sizes of aggregate the two libraries are compared on.
	signerCounts = []int{1, 2, 67, 100}

	// caseMessage is what the signatures of the cases cover.
	caseMessage = []byte("an object, as its holders attest it")

	// caseIdentity is the identity that claims the keys of the cases.
	caseIdentity = [32]byte{0x01, 0x02, 0x03}
)

// check is one question put to both libraries.
type check struct {
	name      string    // name says what the case is about
	signature []byte    // signature is an aggregate, or a proof of possession
	message   []byte    // message is what the aggregate covers, unused for a proof
	identity  *[32]byte // identity is set for a proof of possession, by the one that claims the key
	keys      [][]byte  // keys are the signers, or the one claimed key
}

// node returns the verdict of the node's library.
func (c check) node() bool {
	if c.identity != nil {
		return attest.VerifyKeyPossession(c.signature, *c.identity, c.keys[0])
	}

	return attest.VerifyAggregated(c.signature, c.message, c.keys)
}

// pure returns the verdict of the pure library.
func (c check) pure() bool {
	if c.identity != nil {
		message := slices.Concat(c.identity[:], c.keys[0])

		return purebls.VerifyAggregated(c.signature, message, possessionTag, c.keys)
	}

	return purebls.VerifyAggregated(c.signature, c.message, signatureTag, c.keys)
}

// caseKey returns the key pair number n, the same on every run.
func caseKey(t testing.TB, n int) *attest.BLSKeyPair {
	t.Helper()

	key, err := attest.GenerateBLSKeyFromSeed(caseSeed(n))
	if err != nil {
		t.Fatalf("generate key %d: %v", n, err)
	}

	return key
}

// caseSeed returns the seed of key number n.
func caseSeed(n int) []byte {
	return binary.BigEndian.AppendUint32(make([]byte, 28), uint32(n))
}

// aggregateOf returns the public keys of the first signers and their aggregate over message.
func aggregateOf(t testing.TB, signers int, message []byte) (keys [][]byte, signature []byte) {
	t.Helper()

	var parts [][]byte

	for n := range signers {
		key := caseKey(t, n)
		keys = append(keys, key.PublicKeyBytes())
		parts = append(parts, key.Sign(message))
	}

	return keys, combine(t, parts)
}

// combine aggregates signatures.
func combine(t testing.TB, parts [][]byte) []byte {
	t.Helper()

	signature, err := attest.AggregateSignatures(parts)
	if err != nil {
		t.Fatalf("aggregate: %v", err)
	}

	return signature
}

// signUnderPossessionTag returns the aggregate of the first signers over message, under the
// tag of the proofs of possession.
func signUnderPossessionTag(t testing.TB, signers int, message []byte) []byte {
	t.Helper()

	var parts [][]byte

	for n := range signers {
		secret := blst.KeyGen(caseSeed(n))
		parts = append(parts, new(blst.P2Affine).Sign(secret, message, possessionTag).Compress())
	}

	return combine(t, parts)
}

// acceptedCases returns what both libraries must accept.
func acceptedCases(t testing.TB) []check {
	t.Helper()

	var list []check

	for _, signers := range signerCounts {
		keys, signature := aggregateOf(t, signers, caseMessage)
		list = append(list, check{name: fmt.Sprintf("%d signers", signers),
			signature: signature, message: caseMessage, keys: keys})
	}

	key := caseKey(t, 0)

	return append(list, check{name: "possession",
		signature: key.ProveKeyPossession(caseIdentity), identity: &caseIdentity, keys: [][]byte{key.PublicKeyBytes()}})
}

// forgedCases returns well-formed points that do not belong together.
func forgedCases(t testing.TB) []check {
	t.Helper()

	var list []check
	stranger := caseKey(t, 1000).PublicKeyBytes()

	for _, signers := range signerCounts {
		keys, signature := aggregateOf(t, signers, caseMessage)
		replaced := append(slices.Clone(keys[1:]), stranger)
		added := append(slices.Clone(keys), stranger)

		add := func(what string, signature, message []byte, keys [][]byte) {
			name := fmt.Sprintf("%d signers, %s", signers, what)
			list = append(list, check{name: name, signature: signature, message: message, keys: keys})
		}

		add("one replaced", signature, caseMessage, replaced)
		add("one key missing", signature, caseMessage, keys[1:])
		add("one key added", signature, caseMessage, added)
		add("another message", signature, []byte("another message"), keys)
		add("another tag", signUnderPossessionTag(t, signers, caseMessage), caseMessage, keys)
	}

	return append(list, forgedPossessions(t)...)
}

// forgedPossessions returns proofs of possession that prove something else.
func forgedPossessions(t testing.TB) []check {
	t.Helper()

	key := caseKey(t, 0)
	public := key.PublicKeyBytes()
	proof := key.ProveKeyPossession(caseIdentity)
	otherIdentity := [32]byte{0x09}
	covered := slices.Concat(caseIdentity[:], public)

	return []check{
		{name: "possession, another identity", signature: proof, identity: &otherIdentity, keys: [][]byte{public}},
		{name: "possession, another key", signature: proof, identity: &caseIdentity, keys: [][]byte{caseKey(t, 1).PublicKeyBytes()}},
		{name: "possession, another tag", signature: key.Sign(covered), identity: &caseIdentity, keys: [][]byte{public}},
		{name: "proof of possession as a signature", signature: proof, message: covered, keys: [][]byte{public}},
	}
}

// malformedCases returns every malformed point, in place of a signature then of a key, for an
// aggregate and for a proof of possession.
func malformedCases(t testing.TB) []check {
	t.Helper()

	key := caseKey(t, 0)
	public := key.PublicKeyBytes()
	signature := key.Sign(caseMessage)
	proof := key.ProveKeyPossession(caseIdentity)
	list := []check{{name: "no keys", signature: signature, message: caseMessage}}

	for _, bad := range malformedFrom(signature) {
		list = append(list, check{name: "signature, " + bad.name,
			signature: bad.bytes, message: caseMessage, keys: [][]byte{public}})
	}

	for _, bad := range malformedFrom(proof) {
		list = append(list, check{name: "proof, " + bad.name,
			signature: bad.bytes, identity: &caseIdentity, keys: [][]byte{public}})
	}

	for _, bad := range malformedFrom(public) {
		list = append(list,
			check{name: "key, " + bad.name, signature: signature, message: caseMessage, keys: [][]byte{bad.bytes}},
			check{name: "claimed key, " + bad.name, signature: proof, identity: &caseIdentity, keys: [][]byte{bad.bytes}})
	}

	list = append(list, aliasCases(t)...)
	list = append(list, uncompressedCases(t)...)
	list = append(list, outsideCases(t)...)

	return append(list, infinityCases(t)...)
}

// aliasCases returns valid signatures and keys with one coordinate written above the modulus.
func aliasCases(t testing.TB) []check {
	t.Helper()

	var list []check

	for n := 0; len(list) < 3; n++ {
		key := caseKey(t, n)
		public, signature := key.PublicKeyBytes(), key.Sign(caseMessage)
		aliasKey, aliasFirst := aliasCoordinate(public, 0), aliasCoordinate(signature, 0)
		aliasSecond := aliasCoordinate(signature, coordinateSize)

		// Not every coordinate leaves room for the modulus: take a signer for which all do.
		if aliasKey == nil || aliasFirst == nil || aliasSecond == nil {
			continue
		}

		list = []check{
			{name: "key above the modulus", signature: signature, message: caseMessage, keys: [][]byte{aliasKey}},
			{name: "signature above the modulus, first half", signature: aliasFirst, message: caseMessage, keys: [][]byte{public}},
			{name: "signature above the modulus, second half", signature: aliasSecond, message: caseMessage, keys: [][]byte{public}},
		}
	}

	return list
}

// uncompressedCases returns a valid signature and a valid key in their longer encoding, which
// the node does not take.
func uncompressedCases(t testing.TB) []check {
	t.Helper()

	key := caseKey(t, 0)
	public, signature := key.PublicKeyBytes(), key.Sign(caseMessage)
	longKey := new(blst.P1Affine).Uncompress(public).Serialize()
	longSignature := new(blst.P2Affine).Uncompress(signature).Serialize()

	return []check{
		{name: "key, uncompressed", signature: signature, message: caseMessage, keys: [][]byte{longKey}},
		{name: "signature, uncompressed", signature: longSignature, message: caseMessage, keys: [][]byte{public}},
	}
}

// outsideCases returns points of the curves that are not in the subgroups. With the last two,
// the pairing equation holds.
func outsideCases(t testing.TB) []check {
	t.Helper()

	key := caseKey(t, 0)
	public, signature := key.PublicKeyBytes(), key.Sign(caseMessage)

	named := func(name string, signature, key []byte) check {
		return check{name: name, signature: signature, message: caseMessage, keys: [][]byte{key}}
	}

	return []check{
		named("key outside the subgroup", signature, keyOutside(t).Compress()),
		named("signature outside the subgroup", signatureOutside(t).Compress(), public),
		named("key plus torsion", signature, keyPlusTorsion(t, public)),
		named("signature plus torsion", signaturePlusTorsion(t, signature), public),
	}
}

// infinityCases returns the cases where the pairing equation holds for any message, because
// both sides of it are at infinity.
func infinityCases(t testing.TB) []check {
	t.Helper()

	public := caseKey(t, 0).PublicKeyBytes()
	nothing := infinity(attest.BLSSignatureSize)
	noKey := infinity(attest.BLSPublicKeySize)

	return []check{
		{name: "all at infinity, one key", signature: nothing, message: caseMessage, keys: [][]byte{noKey}},
		{name: "all at infinity, two keys", signature: nothing, message: caseMessage, keys: [][]byte{noKey, noKey}},
		{name: "all at infinity, a key and its opposite", signature: nothing, message: caseMessage, keys: [][]byte{public, negated(public)}},
		{name: "all at infinity, possession", signature: nothing, identity: &caseIdentity, keys: [][]byte{noKey}},
	}
}

// oddCases returns aggregates that are unusual without being malformed. What matters is that
// the libraries agree, whatever they answer.
func oddCases(t testing.TB) []check {
	t.Helper()

	key := caseKey(t, 0)
	public, signature := key.PublicKeyBytes(), key.Sign(caseMessage)
	other := caseKey(t, 1).PublicKeyBytes()
	twice := combine(t, [][]byte{signature, signature})

	return []check{
		{name: "a key at infinity beside the signer", signature: signature, message: caseMessage, keys: [][]byte{public, infinity(len(public))}},
		{name: "two keys that cancel beside the signer", signature: signature, message: caseMessage, keys: [][]byte{public, other, negated(other)}},
		{name: "one signer counted twice", signature: twice, message: caseMessage, keys: [][]byte{public, public}},
		{name: "an empty message", signature: key.Sign(nil), keys: [][]byte{public}},
		{name: "a malformed key beside the signer", signature: signature, message: caseMessage, keys: [][]byte{public, keyOutside(t).Compress()}},
	}
}
