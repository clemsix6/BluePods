package genesis

import (
	"encoding/hex"
	"fmt"
)

// Hex32 is a 32-byte value of a network file, written as lowercase hex.
type Hex32 [32]byte

// Hex48 is a 48-byte value of a network file, written as lowercase hex.
type Hex48 [48]byte

// Hex96 is a 96-byte value of a network file, written as lowercase hex.
type Hex96 [96]byte

// MarshalText writes the value as lowercase hex.
func (h Hex32) MarshalText() ([]byte, error) { return encodeHex(h[:]), nil }

// UnmarshalText reads the one accepted spelling of the value.
func (h *Hex32) UnmarshalText(text []byte) error { return decodeHex(h[:], text) }

// MarshalText writes the value as lowercase hex.
func (h Hex48) MarshalText() ([]byte, error) { return encodeHex(h[:]), nil }

// UnmarshalText reads the one accepted spelling of the value.
func (h *Hex48) UnmarshalText(text []byte) error { return decodeHex(h[:], text) }

// MarshalText writes the value as lowercase hex.
func (h Hex96) MarshalText() ([]byte, error) { return encodeHex(h[:]), nil }

// UnmarshalText reads the one accepted spelling of the value.
func (h *Hex96) UnmarshalText(text []byte) error { return decodeHex(h[:], text) }

// encodeHex returns the lowercase hex form of value.
func encodeHex(value []byte) []byte {
	return []byte(hex.EncodeToString(value))
}

// decodeHex fills dst from text, which must hold exactly two lowercase hex
// digits per byte of dst.
func decodeHex(dst, text []byte) error {
	if len(text) != hex.EncodedLen(len(dst)) {
		return fmt.Errorf("want %d hex digits, got %d", hex.EncodedLen(len(dst)), len(text))
	}

	for _, c := range text {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return fmt.Errorf("want lowercase hex digits, got %q", c)
		}
	}

	if _, err := hex.Decode(dst, text); err != nil {
		return fmt.Errorf("decode hex:\n%w", err)
	}

	return nil
}
