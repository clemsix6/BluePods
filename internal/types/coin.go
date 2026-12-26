package types

import (
	"encoding/binary"
	"fmt"

	flatbuffers "github.com/google/flatbuffers/go"
)

// coinContentSize is the serialized length of a coin's content: its balance alone.
const coinContentSize = 8

// Encode serializes the object as a standalone buffer. A copy of an object is
// always UnPack, a change, then Encode or Pack: the generated pair follows the
// schema, so a copy cannot drop a field.
func (t *ObjectT) Encode() []byte {
	builder := flatbuffers.NewBuilder(512)
	builder.Finish(t.Pack(builder))

	return builder.FinishedBytes()
}

// CoinBalance returns the balance a coin holds. It is the single definition of
// what a coin is, and it refuses everything else: an object of another kind, a
// replicated one, whose balance only its holders could read, or a content that
// is not exactly a balance.
func CoinBalance(obj *Object) (uint64, error) {
	if kind := obj.Kind(); kind != ObjectKindCoin {
		return 0, fmt.Errorf("not a coin: kind %s", kind)
	}

	if replication := obj.Replication(); replication != 0 {
		return 0, fmt.Errorf("coin is not a singleton: replication=%d", replication)
	}

	content := obj.ContentBytes()
	if len(content) != coinContentSize {
		return 0, fmt.Errorf("coin content is %d bytes, want %d", len(content), coinContentSize)
	}

	return binary.LittleEndian.Uint64(content), nil
}

// CoinContent serializes a coin's content.
func CoinContent(balance uint64) []byte {
	return binary.LittleEndian.AppendUint64(nil, balance)
}
