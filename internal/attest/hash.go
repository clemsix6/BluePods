package attest

import (
	"encoding/binary"

	"github.com/zeebo/blake3"

	"BluePods/internal/types"
)

// ComputeObjectHash returns the message a holder signs to attest an object, and
// the one a quorum proof is verified against. It covers every field of the
// object: anything left out could be rewritten in the copy a transaction carries
// without invalidating the proof, and that copy is what pods execute on. Binding
// the identity stops a proof collected for one object from vouching for another.
//
// Every variable-length field is preceded by its length, so two different objects
// never produce the same message. Signers and verifiers must all call this
// function, on the object itself, so none of them can leave a field out.
func ComputeObjectHash(obj *types.Object) [32]byte {
	var msg []byte

	for _, field := range [][]byte{obj.IdBytes(), obj.OwnerBytes(), obj.ContentBytes()} {
		msg = binary.BigEndian.AppendUint32(msg, uint32(len(field)))
		msg = append(msg, field...)
	}

	msg = binary.BigEndian.AppendUint64(msg, obj.Version())
	msg = binary.BigEndian.AppendUint16(msg, obj.Replication())
	msg = binary.BigEndian.AppendUint64(msg, obj.Fees())
	msg = append(msg, obj.ParentKind(), byte(obj.Kind()))

	return blake3.Sum256(msg)
}

// ContentHash returns what every node keeps of the body of a replicated object: the
// hash of its kind and content. Neither a transfer nor a change of parent alters it, so
// a node that holds no body can still tell whether one is genuine.
func ContentHash(kind types.ObjectKind, content []byte) [32]byte {
	return blake3.Sum256(append([]byte{byte(kind)}, content...))
}
