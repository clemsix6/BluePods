package purebls

import (
	"github.com/cloudflare/circl/ecc/bls12381"
)

// VerifyAggregated reports whether signature is the aggregate of one signature per key over
// message, under the domain separation tag.
//
// It refuses keys that add up to infinity: with a signature at infinity, the pairing equation
// then holds for any message.
func VerifyAggregated(signature, message, tag []byte, publicKeys [][]byte) bool {
	key, ok := aggregateKeys(publicKeys)
	if !ok || key.IsIdentity() {
		return false
	}

	// SetBytes also takes the uncompressed form, which the node's library does not.
	sig := new(bls12381.G2)
	if len(signature) != bls12381.G2SizeCompressed || sig.SetBytes(signature) != nil {
		return false
	}

	hashed := new(bls12381.G2)
	hashed.Hash(message, tag)

	// e(key, hashed) = e(generator, sig), written as one product that must be the identity.
	product := bls12381.ProdPairFrac(
		[]*bls12381.G1{key, bls12381.G1Generator()},
		[]*bls12381.G2{hashed, sig},
		[]int{1, -1},
	)

	return product.IsIdentity()
}

// aggregateKeys adds up compressed public keys. It reports false when there are none, or when
// one is malformed or outside the subgroup.
func aggregateKeys(publicKeys [][]byte) (*bls12381.G1, bool) {
	if len(publicKeys) == 0 {
		return nil, false
	}

	sum := new(bls12381.G1)
	sum.SetIdentity()

	for _, raw := range publicKeys {
		key := new(bls12381.G1)
		if len(raw) != bls12381.G1SizeCompressed || key.SetBytes(raw) != nil {
			return nil, false
		}

		sum.Add(sum, key)
	}

	return sum, true
}
