package consensus

import (
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/events"
	"BluePods/internal/events/eventstest"
	"BluePods/internal/types"
)

// TestExecuteTx_ReplicatedMutationVerdictUniformAcrossHoldership replays the
// SAME committed attested transaction — a transfer mutating a replication-3
// object whose attested copy rides in the ATX — on two nodes: one that holds
// the object's content locally and one that does not. A replicated object's
// content lives only on its holders, so the commit verdict must be derived
// from the tracker (identical on every node), never from a holdership-dependent
// local lookup. The two nodes must therefore agree on
// the tx.committed verdict (success and fail reason).
func TestExecuteTx_ReplicatedMutationVerdictUniformAcrossHoldership(t *testing.T) {
	buf := captureEvents(t)

	sender := Hash{0x11}
	objID := Hash{0x77}
	gasCoin := Hash{0xFE}
	const maxGas = 1000

	// The single committed transaction both nodes replay. The object belongs to
	// the sender, so the transfer is legitimate and must succeed on both.
	atxBytes := buildReplicatedTransferATX(t, sender, objID, sender, 3, gasCoin, maxGas)

	holderSuccess, holderReason := replayReplicatedMutationVerdict(t, buf, atxBytes, objID, sender, gasCoin, true)
	nonHolderSuccess, nonHolderReason := replayReplicatedMutationVerdict(t, buf, atxBytes, objID, sender, gasCoin, false)

	if holderSuccess != nonHolderSuccess || holderReason != nonHolderReason {
		t.Fatalf("commit verdict diverges by holdership: holder=(success=%v reason=%q) non-holder=(success=%v reason=%q)",
			holderSuccess, holderReason, nonHolderSuccess, nonHolderReason)
	}
	if !holderSuccess {
		t.Fatalf("the owner's own transfer was rejected: %q", holderReason)
	}
}

// replayReplicatedMutationVerdict commits atxBytes on a fresh node and returns
// its tx.committed verdict. hasContent decides whether this node holds the
// replicated object locally: a holder has it in its coin store and executes,
// a non-holder has neither the content nor holdership. buf accumulates the
// captured event stream and is reset before the replay.
func replayReplicatedMutationVerdict(t *testing.T, buf *eventstest.Buffer, atxBytes []byte, objID, objOwner, gasCoin Hash, hasContent bool) (bool, string) {
	t.Helper()

	buf.Reset()

	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	dag := New(db, vs, &mockBroadcaster{}, testSystemPod, 0, validators[0].privKey, nil)
	t.Cleanup(dag.Close)
	disableTxAuth(dag)

	// The ownership check needs a coin store; mustFeeParams forbids leaving
	// feeParams nil once a real gas-coin-bearing tx reaches deductFees, so a
	// real schedule is wired and a funded gas coin (owned by the sender,
	// distinct from the object under test) keeps the ownership check the
	// only discriminating factor.
	coinStore := newMockCoinStore()
	if hasContent {
		coinStore.SetObject(buildTestCoinObject(objID, 0, objOwner, 3))
	}
	dag.tracker.trackObject(objID, 0, 3, 0, keyRootKind, objOwner)
	feeParams := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &feeParams, func([32]byte, int) []Hash { return nil })
	coinStore.SetObject(buildTestCoinObject(gasCoin, 1_000_000, objOwner, 0))

	dag.SetIsHolder(func(id [32]byte, replication uint16) bool {
		return replication == 0 || hasContent
	})

	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	recs := eventsNamed(t, buf, events.EvTxCommitted)
	if len(recs) != 1 {
		t.Fatalf("want exactly 1 tx.committed event, got %d: %v", len(recs), recs)
	}

	success, _ := recs[0]["success"].(bool)
	reason, _ := recs[0]["reason"].(string)

	return success, reason
}

// buildReplicatedTransferATX builds an attested "transfer" transaction mutating
// objID, with the attested replicated object (owner objOwner, given replication)
// carried in the ATX Objects vector under a proof nothing verifies here, so the
// transaction reaches the ownership check.
func buildReplicatedTransferATX(t *testing.T, sender, objID, objOwner Hash, replication uint16, gasCoin Hash, maxGas uint64) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	mutVec := buildObjectRefVector(builder, []objectRef{{id: objID, version: 0}}, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString("transfer")
	gasCoinVec := builder.CreateByteVector(gasCoin[:])

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddMaxGas(builder, maxGas)
	types.TransactionAddGasCoin(builder, gasCoinVec)
	types.TransactionAddMutableRefs(builder, mutVec)
	txOff := types.TransactionEnd(builder)

	objIDVec := builder.CreateByteVector(objID[:])
	objOwnerVec := builder.CreateByteVector(objOwner[:])
	objContentVec := builder.CreateByteVector([]byte("replicated payload"))

	types.ObjectStart(builder)
	types.ObjectAddId(builder, objIDVec)
	types.ObjectAddVersion(builder, 0)
	types.ObjectAddOwner(builder, objOwnerVec)
	types.ObjectAddReplication(builder, replication)
	types.ObjectAddContent(builder, objContentVec)
	objOff := types.ObjectEnd(builder)

	types.AttestedTransactionStartObjectsVector(builder, 1)
	builder.PrependUOffsetT(objOff)
	objVec := builder.EndVector(1)

	proofOff := buildProof(builder, objID, nil)

	types.AttestedTransactionStartProofsVector(builder, 1)
	builder.PrependUOffsetT(proofOff)
	prfVec := builder.EndVector(1)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}
