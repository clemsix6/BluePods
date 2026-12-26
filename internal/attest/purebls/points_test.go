//go:build !js

package purebls_test

import (
	"fmt"
	"math/big"
	"testing"

	blst "github.com/supranational/blst/bindings/go"
)

var (
	// fieldModulus is the modulus of the field the coordinates of a point live in.
	fieldModulus = hexInt("1a0111ea397fe69a4b1ba7b6434bacd764774b84f38512bf6730d2a0f6b0f6241eabfffeb153ffffb9feffffffffaaab")

	// groupOrder is the order of the subgroup keys and signatures belong to.
	groupOrder = hexInt("73eda753299d7d483339d80809a1d80553bda402fffe5bfeffffffff00000001")

	// coordinateLimit bounds what the encoding of a leading coordinate can hold, once the
	// flag bits are set aside.
	coordinateLimit = new(big.Int).Lsh(big.NewInt(1), coordinateBits)
)

const (
	coordinateSize = 48  // coordinateSize is the size in bytes of one encoded field element
	coordinateBits = 381 // coordinateBits is the size in bits of a leading one, without its flags

	flagCompressed = 0x80 // flagCompressed marks a compressed point
	flagInfinity   = 0x40 // flagInfinity marks the point at infinity
	flagMask       = 0xE0 // flagMask covers the flags of the first byte
)

// hexInt reads a hexadecimal constant.
func hexInt(s string) *big.Int {
	n, ok := new(big.Int).SetString(s, 16)
	if !ok {
		panic("bad hexadecimal constant")
	}

	return n
}

// encoding is a named byte string given in place of a point.
type encoding struct {
	name  string // name says what is wrong with it
	bytes []byte // bytes is the encoding
}

// malformedFrom derives from a valid compressed point the encodings no verifier may take for
// a point of the subgroup, or for the one that made the signature.
func malformedFrom(point []byte) []encoding {
	list := []encoding{
		{"empty", nil},
		{"one byte short", point[:len(point)-1]},
		{"one byte long", append(clone(point), 0)},
		{"infinity", infinity(len(point))},
	}

	for _, at := range []int{0, len(point) - 1} {
		for bit := range 8 {
			flipped := clone(point)
			flipped[at] ^= 1 << bit
			list = append(list, encoding{fmt.Sprintf("byte %d bit %d flipped", at, bit), flipped})
		}
	}

	return append(list, strayInfinities(len(point))...)
}

// strayInfinities returns encodings of infinity with one bit that should not be there.
func strayInfinities(size int) []encoding {
	list := []encoding{}

	for _, stray := range []struct {
		at  int  // at is the byte that receives the bit
		bit byte // bit is the bit that should be clear
	}{{0, 0x20}, {0, 0x10}, {0, 0x01}, {1, 0x80}, {size / 2, 0x01}, {size - 1, 0x01}} {
		raw := infinity(size)
		raw[stray.at] |= stray.bit
		list = append(list, encoding{fmt.Sprintf("infinity with bit %#02x of byte %d", stray.bit, stray.at), raw})
	}

	return list
}

// infinity returns the compressed encoding of the point at infinity.
func infinity(size int) []byte {
	raw := make([]byte, size)
	raw[0] = flagCompressed | flagInfinity

	return raw
}

// aliasCoordinate adds the modulus to the coordinate encoded at offset: the same number for
// arithmetic that reduces, and an encoding that must be refused. It returns nil when the
// result does not fit.
func aliasCoordinate(point []byte, offset int) []byte {
	raw := clone(point)
	field := raw[offset : offset+coordinateSize]

	limit := new(big.Int).Lsh(big.NewInt(1), 8*coordinateSize)
	flags := byte(0)

	if offset == 0 {
		limit = coordinateLimit
		flags = field[0] & flagMask
		field[0] &^= flagMask
	}

	sum := new(big.Int).SetBytes(field)
	sum.Add(sum, fieldModulus)

	if sum.Cmp(limit) >= 0 {
		return nil
	}

	sum.FillBytes(field)
	field[0] |= flags

	return raw
}

// keyOutside returns a point of the curve of the keys, outside the subgroup.
func keyOutside(t testing.TB) *blst.P1Affine {
	t.Helper()

	for x := range byte(255) {
		raw := make([]byte, blst.BLST_P1_COMPRESS_BYTES)
		raw[0], raw[len(raw)-1] = flagCompressed, x

		if point := new(blst.P1Affine).Uncompress(raw); point != nil && !point.InG1() {
			return point
		}
	}

	t.Fatal("no point found outside the subgroup")

	return nil
}

// signatureOutside returns a point of the curve of the signatures, outside the subgroup.
func signatureOutside(t testing.TB) *blst.P2Affine {
	t.Helper()

	for x := range byte(255) {
		raw := make([]byte, blst.BLST_P2_COMPRESS_BYTES)
		raw[0], raw[len(raw)-1] = flagCompressed, x

		if point := new(blst.P2Affine).Uncompress(raw); point != nil && !point.InG2() {
			return point
		}
	}

	t.Fatal("no point found outside the subgroup")

	return nil
}

// keyPlusTorsion adds to a key a point the pairing does not see. The equation still holds
// with the result, so only a subgroup check refuses it.
func keyPlusTorsion(t testing.TB, key []byte) []byte {
	t.Helper()

	outside := keyOutside(t)
	sum := new(blst.P1)

	for i := groupOrder.BitLen() - 1; i >= 0; i-- {
		sum.AddAssign(new(blst.P1).Add(sum))
		if groupOrder.Bit(i) == 1 {
			sum.AddAssign(outside)
		}
	}

	return sum.AddAssign(new(blst.P1Affine).Uncompress(key)).ToAffine().Compress()
}

// signaturePlusTorsion is keyPlusTorsion for a signature.
func signaturePlusTorsion(t testing.TB, signature []byte) []byte {
	t.Helper()

	outside := signatureOutside(t)
	sum := new(blst.P2)

	for i := groupOrder.BitLen() - 1; i >= 0; i-- {
		sum.AddAssign(new(blst.P2).Add(sum))
		if groupOrder.Bit(i) == 1 {
			sum.AddAssign(outside)
		}
	}

	return sum.AddAssign(new(blst.P2Affine).Uncompress(signature)).ToAffine().Compress()
}

// negated returns the opposite of a compressed point: its sign flag flipped.
func negated(point []byte) []byte {
	raw := clone(point)
	raw[0] ^= flagMask &^ (flagCompressed | flagInfinity)

	return raw
}

// clone copies bytes so that a case never changes another.
func clone(raw []byte) []byte {
	return append([]byte{}, raw...)
}
