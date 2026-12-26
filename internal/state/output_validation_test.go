package state

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// TestValidateOutput_ShardedDeletionWithoutCreationRejected verifies that a pod
// cannot delete a sharded object in a transaction that creates nothing: only its
// holders execute it, so the others would keep the object.
func TestValidateOutput_ShardedDeletionWithoutCreationRejected(t *testing.T) {
	db := newTestStorage(t)
	s := New(db, nil)

	sender := Hash{0x01}
	shardedID := Hash{0x60}
	inputs := []*types.Object{
		objectFromBytes(buildObjectWithParent(shardedID, sender, 10, parentKindKeyRoot, []byte("sharded"))),
	}

	tx := buildReferencingTx(sender, []refSpec{{id: shardedID, hasID: true}})
	output := buildDeletedOutput([]Hash{shardedID})
	out := types.GetRootAsPodExecuteOutput(output, 0)

	if err := s.validateOutput(out, tx, Hash{}, inputs); err == nil {
		t.Error("a pod deleted a sharded object in a transaction only its holders execute")
	}
}

// buildReferencingTx builds a Transaction with an explicit sender, no
// created_objects_replication entries, and the given mutable references
// (direct-ID or domain).
func buildReferencingTx(sender Hash, refs []refSpec) *types.Transaction {
	builder := flatbuffers.NewBuilder(512)

	refOffsets := make([]flatbuffers.UOffsetT, len(refs))
	for i := len(refs) - 1; i >= 0; i-- {
		refOffsets[i] = mutableRefOffset(builder, refs[i])
	}

	types.TransactionStartMutableRefsVector(builder, len(refs))
	for i := len(refOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(refOffsets[i])
	}
	mutRefsVec := builder.EndVector(len(refs))

	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))

	types.TransactionStart(builder)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddMutableRefs(builder, mutRefsVec)
	txOffset := types.TransactionEnd(builder)

	builder.Finish(txOffset)

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}
