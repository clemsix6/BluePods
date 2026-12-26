package genesis

import (
	"testing"

	"BluePods/test/fuzzguard"
)

// FuzzRegisterValidatorArgs checks the arguments of a registration, which every
// node decodes when it commits one, whoever wrote them.
func FuzzRegisterValidatorArgs(f *testing.F) {
	f.Add([]byte{})
	f.Add(EncodeRegisterValidatorArgs([]byte("127.0.0.1:1"), make([]byte, 48), make([]byte, 96), [32]byte{0x01}))
	// Lengths that wrap around once the size of their own prefix is added.
	f.Add([]byte{0xFC, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0})
	f.Add([]byte{0, 0, 0, 0, 0xF8, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0})

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() {
			DecodeRegisterValidatorArgs(data)
			DecodeRegisterValidatorRewardCoin(data)
		})
	})
}
