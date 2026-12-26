package state

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// TestValidateOutput_CreateUnderDeletedObjectReverts checks that a pod cannot hang a
// new object under one its transaction deletes. The deletion settles once the pod has
// run, so the child would be left under a parent nobody can control again.
func TestValidateOutput_CreateUnderDeletedObjectReverts(t *testing.T) {
	sender, doomed, kept := Hash{0x01}, Hash{0x50}, Hash{0x51}

	s := New(newTestStorage(t), nil)
	s.SetParentValidator(func(byte, [32]byte, [32]byte, *types.Transaction) bool { return true })

	tx := buildReplacingTx(sender, doomed)

	for parent, want := range map[Hash]bool{doomed: false, kept: true} {
		output := buildCreatedParentsOutput([]createdSpec{{owner: parent, parentKind: parentKindObject}})
		err := s.validateOutput(types.GetRootAsPodExecuteOutput(output, 0), tx, Hash{}, nil)
		if got := err == nil; got != want {
			t.Errorf("child under %x: accepted=%v, want %v (%v)", parent[:1], got, want, err)
		}
	}

	// A key is never deleted, even one that happens to spell the object's ID.
	output := buildCreatedParentsOutput([]createdSpec{{owner: doomed, parentKind: parentKindKeyRoot}})
	if err := s.validateOutput(types.GetRootAsPodExecuteOutput(output, 0), tx, Hash{}, nil); err != nil {
		t.Errorf("child under a key: %v", err)
	}
}

// buildReplacingTx builds a transaction that creates one object and deletes another.
func buildReplacingTx(sender, deleted Hash) *types.Transaction {
	builder := flatbuffers.NewBuilder(256)

	types.TransactionStartCreatedObjectsReplicationVector(builder, 1)
	builder.PrependUint16(0)
	created := builder.EndVector(1)
	senderVec := builder.CreateByteVector(sender[:])
	deletedVec := builder.CreateByteVector(deleted[:])

	types.TransactionStart(builder)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddCreatedObjectsReplication(builder, created)
	types.TransactionAddDeletedObjects(builder, deletedVec)
	builder.Finish(types.TransactionEnd(builder))

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}
