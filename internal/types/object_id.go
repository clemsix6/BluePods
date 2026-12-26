package types

import (
	"encoding/binary"

	"github.com/zeebo/blake3"
)

// CreatedObjectID returns the ID of the index-th object a transaction creates.
// It depends on the transaction alone, so every node names the object alike.
func CreatedObjectID(txHash [32]byte, index uint32) [32]byte {
	return blake3.Sum256(binary.LittleEndian.AppendUint32(txHash[:], index))
}
