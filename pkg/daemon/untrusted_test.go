package daemon

import (
	"context"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
)

// TestGetObject_RefusesWrongAnswers checks a node cannot make the daemon stop, or
// attest another object than the one asked for, by what it answers.
func TestGetObject_RefusesWrongAnswers(t *testing.T) {
	wanted := [32]byte{1}

	answers := map[string][]byte{
		"nothing":        {},
		"malformed":      {0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0},
		"cut object":     buildObject(wanted, 1, 3, []byte("content"))[:40],
		"another object": buildObject([32]byte{2}, 1, 3, []byte("content")),
	}

	for name, answer := range answers {
		t.Run(name, func(t *testing.T) {
			holder := newMockHolder(t, answer, false)
			defer holder.node.Close()

			d := newDaemonWithHolders([]*mockHolder{holder})

			if data, err := d.GetObject(wanted); err == nil {
				t.Fatalf("answer accepted as the object: %x", data)
			}

			if _, err := d.SubmitTransaction(context.Background(), txNaming(wanted)); err == nil {
				t.Fatal("transaction submitted on a wrong object")
			}
		})
	}
}

// txNaming builds a raw transaction with one mutable reference.
func txNaming(id [32]byte) []byte {
	b := flatbuffers.NewBuilder(512)
	refs := []genesis.ObjectRefData{{ID: id, Version: 1}}
	b.Finish(genesis.BuildTxTableWithRefs(b, make([]byte, 32), [32]byte{1}, "f", nil, nil, 1, nil, [32]byte{2}, make([]byte, 64), refs, nil))

	return b.FinishedBytes()
}
