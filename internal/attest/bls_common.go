package attest

const (
	// BLSPublicKeySize is the size of a BLS public key in bytes.
	BLSPublicKeySize = 48

	// BLSSignatureSize is the size of a BLS signature in bytes.
	BLSSignatureSize = 96
)

// blsDST is the domain separation tag for BLS signatures.
var blsDST = []byte("BLS_SIG_BLS12381G2_XMD:SHA-256_SSWU_RO_NUL_")

// blsPoPDST is the domain separation tag of the proof-of-possession ciphersuite
// of draft-irtf-cfrg-bls-signature. It MUST differ from blsDST, the basic scheme
// tag every attestation signature uses: the two tags are what keeps a proof of
// possession from being replayed as an attestation signature, and an attestation
// signature from being replayed as a proof of possession.
var blsPoPDST = []byte("BLS_POP_BLS12381G2_XMD:SHA-256_SSWU_RO_POP_")

// possessionMessage builds the signed message of a proof of possession: the
// claiming Ed25519 identity followed by the BLS public key being claimed.
func possessionMessage(identity [32]byte, blsPublicKey []byte) []byte {
	message := make([]byte, 0, len(identity)+len(blsPublicKey))
	message = append(message, identity[:]...)
	message = append(message, blsPublicKey...)

	return message
}

// BuildSignerBitmap creates a bitmap indicating which validators signed.
// indices contains the validator indices that signed, total is the validator count.
func BuildSignerBitmap(indices []int, total int) []byte {
	// Calculate number of bytes needed
	numBytes := (total + 7) / 8
	bitmap := make([]byte, numBytes)

	for _, idx := range indices {
		if idx >= 0 && idx < total {
			bitmap[idx/8] |= 1 << (idx % 8)
		}
	}

	return bitmap
}

// ParseSignerBitmap extracts the validator indices from a bitmap.
func ParseSignerBitmap(bitmap []byte) []int {
	var indices []int

	for byteIdx, b := range bitmap {
		for bit := 0; bit < 8; bit++ {
			if b&(1<<bit) != 0 {
				indices = append(indices, byteIdx*8+bit)
			}
		}
	}

	return indices
}
