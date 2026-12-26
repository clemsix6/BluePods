package consensus

import (
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// =============================================================================
// Object Tracker Tests (basic — full tests in tracker_test.go)
// =============================================================================

// TestTrackerCheckAndUpdate tests basic version check and increment.
func TestTrackerCheckAndUpdate(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}
	tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})

	if !ot.checkAndUpdate(tx) {
		t.Fatal("first tx should succeed (version 0 matches default)")
	}

	if v := ot.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1, got %d", v)
	}
}

// TestTrackerConflict tests that a duplicate version causes conflict.
func TestTrackerConflict(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}

	tx1 := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})
	if !ot.checkAndUpdate(tx1) {
		t.Fatal("tx1 should succeed")
	}

	// tx2 expects version 0 but current is now 1
	tx2 := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: 0}})
	if ot.checkAndUpdate(tx2) {
		t.Fatal("tx2 should fail: version conflict")
	}
}

// TestTrackerSequential tests sequential version increments.
func TestTrackerSequential(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x01}

	for i := uint64(0); i < 5; i++ {
		tx := buildTxWithMutables(t, nil, []objectRef{{id: objID, version: i}})

		if !ot.checkAndUpdate(tx) {
			t.Fatalf("tx at version %d should succeed", i)
		}

		if v := ot.getVersion(objID); v != i+1 {
			t.Fatalf("after version %d: expected %d, got %d", i, i+1, v)
		}
	}
}

// TestTrackerMultipleObjects tests tracking multiple objects independently.
func TestTrackerMultipleObjects(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	obj1 := Hash{0x01}
	obj2 := Hash{0x02}

	tx := buildTxWithMutables(t, nil, []objectRef{
		{id: obj1, version: 0},
		{id: obj2, version: 0},
	})

	if !ot.checkAndUpdate(tx) {
		t.Fatal("tx should succeed")
	}

	if v := ot.getVersion(obj1); v != 1 {
		t.Fatalf("obj1: expected version 1, got %d", v)
	}

	if v := ot.getVersion(obj2); v != 1 {
		t.Fatalf("obj2: expected version 1, got %d", v)
	}
}

// TestTrackerReadObjectConflict tests that ReadObjects versions are also checked.
func TestTrackerReadObjectConflict(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	readObj := Hash{0x01}
	mutObj := Hash{0x02}

	// First bump readObj version
	tx1 := buildTxWithMutables(t, nil, []objectRef{{id: readObj, version: 0}})
	if !ot.checkAndUpdate(tx1) {
		t.Fatal("tx1 should succeed")
	}

	// tx2 reads readObj at version 0 (stale), should fail
	tx2 := buildTxWithMutables(t,
		[]objectRef{{id: readObj, version: 0}},
		[]objectRef{{id: mutObj, version: 0}},
	)

	if ot.checkAndUpdate(tx2) {
		t.Fatal("tx2 should fail: read object version conflict")
	}
}

// TestTrackerExportImport tests snapshot export and import.
func TestTrackerExportImport(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	obj1, obj2 := Hash{0x01}, Hash{0x02}
	ot.trackObject(obj1, 5, 10, 0, 0, Hash{})
	ot.trackObject(obj2, 10, 20, 0, 0, Hash{})

	entries := ot.Export()
	if len(entries) != 2 {
		t.Fatalf("expected 2 entries, got %d", len(entries))
	}

	db2 := newTestStorage(t)
	ot2 := newObjectTracker(db2)
	ot2.Import(entries)

	if v := ot2.getVersion(obj1); v != 5 {
		t.Fatalf("obj1: expected 5, got %d", v)
	}

	if v := ot2.getVersion(obj2); v != 10 {
		t.Fatalf("obj2: expected 10, got %d", v)
	}

	if r := ot2.getReplication(obj1); r != 10 {
		t.Fatalf("obj1: expected replication 10, got %d", r)
	}

	if r := ot2.getReplication(obj2); r != 20 {
		t.Fatalf("obj2: expected replication 20, got %d", r)
	}
}

// TestTrackerDeleteObject verifies deleteObject removes an object from the tracker.
func TestTrackerDeleteObject(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	objID := Hash{0x03}
	ot.trackObject(objID, 5, 10, 0, 0, Hash{})

	// Verify it exists
	if v := ot.getVersion(objID); v != 5 {
		t.Fatalf("expected version 5, got %d", v)
	}

	ot.deleteObject(objID)

	// Should return 0 (default for missing)
	if v := ot.getVersion(objID); v != 0 {
		t.Errorf("expected version 0 after delete, got %d", v)
	}

	if r := ot.getReplication(objID); r != 0 {
		t.Errorf("expected replication 0 after delete, got %d", r)
	}
}

// TestTrackerDeleteNonExistent verifies deleting a non-existent object doesn't panic.
func TestTrackerDeleteNonExistent(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	// Should not panic
	ot.deleteObject(Hash{0xFF})
}

// =============================================================================
// Commit Path Tests
// =============================================================================

// TestExecuteTxVersionConflict tests that version conflicts reject the tx.
func TestExecuteTxVersionConflict(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	objID := Hash{0x10}

	// Pre-set version to 3
	dag.tracker.trackObject(objID, 3, 0, 0, 0, Hash{})

	// Build ATX expecting version 0 (stale)
	atxBytes := buildTestATX(t, "test_func", nil, []objectRef{{id: objID, version: 0}}, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 0, Hash{}, nil, Hash{})

	// Tx should fail, version should NOT have been incremented
	if v := dag.tracker.getVersion(objID); v != 3 {
		t.Fatalf("version should stay at 3 after conflict, got %d", v)
	}
}

// TestExecuteTxVersionSuccess tests that a valid tx increments versions.
func TestExecuteTxVersionSuccess(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	objID := Hash{0x10}

	// Build ATX expecting version 0 (matches default)
	atxBytes := buildTestATX(t, "test_func", nil, []objectRef{{id: objID, version: 0}}, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 0, Hash{}, nil, Hash{})

	// Version should be incremented
	if v := dag.tracker.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1 after success, got %d", v)
	}
}

// TestShouldExecuteHolder tests that holders execute transactions.
func TestShouldExecuteHolder(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	holderObj := Hash{0x10}

	// Configure isHolder to say we are holder of holderObj
	dag.isHolder = func(objectID [32]byte, replication uint16) bool {
		return objectID == holderObj
	}

	// ATX with holderObj as standard object (replication=50)
	atxBytes := buildTestATXWithObjects(t, "test_func",
		[]objectRef{{id: holderObj, version: 0}},
		[]testObject{{id: holderObj, replication: 50}},
	)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	if !dag.shouldExecute(atx, tx) {
		t.Fatal("should execute: we are holder of holderObj")
	}
}

// TestShouldExecuteNotHolder tests that non-holders skip execution.
func TestShouldExecuteNotHolder(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	otherObj := Hash{0x20}

	// We are NOT a holder of anything
	dag.isHolder = func(objectID [32]byte, replication uint16) bool {
		return false
	}

	atxBytes := buildTestATXWithObjects(t, "test_func",
		[]objectRef{{id: otherObj, version: 0}},
		[]testObject{{id: otherObj, replication: 50}},
	)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	if dag.shouldExecute(atx, tx) {
		t.Fatal("should NOT execute: we are not holder")
	}
}

// TestShouldExecuteSingleton tests that singletons (not in ATX objects) trigger execution.
func TestShouldExecuteSingleton(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	singletonObj := Hash{0x30}

	// Singletons: isHolder returns true for replication=0
	dag.isHolder = func(objectID [32]byte, replication uint16) bool {
		return replication == 0
	}

	// ATX with singleton (not in Objects vector, so replication defaults to 0)
	atxBytes := buildTestATX(t, "test_func", nil, []objectRef{{id: singletonObj, version: 0}}, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	if !dag.shouldExecute(atx, tx) {
		t.Fatal("should execute: singletons not in ATX → replication=0 → all validators hold them")
	}
}

// TestShouldExecuteNoSharding tests that without isHolder configured, all txs execute.
func TestShouldExecuteNoSharding(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// isHolder not set (nil)
	objID := Hash{0x10}
	atxBytes := buildTestATXWithObjects(t, "test_func",
		[]objectRef{{id: objID, version: 0}},
		[]testObject{{id: objID, replication: 50}},
	)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	if !dag.shouldExecute(atx, tx) {
		t.Fatal("should execute: no sharding configured → execute everything")
	}
}

// TestCreatesObjectsAllValidatorsExecute tests that max_create_objects>0 skips holder check.
func TestCreatesObjectsAllValidatorsExecute(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Not a holder of anything
	dag.isHolder = func(objectID [32]byte, replication uint16) bool {
		return false
	}

	objID := Hash{0x10}

	// Build ATX with max_create_objects=1
	atxBytes := buildTestATX(t, "test_func", nil, []objectRef{{id: objID, version: 0}}, 1)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	// max_create_objects check happens in executeTx, not shouldExecute directly
	// The check is: if tx.CreatedObjectsReplicationLength() == 0 && !d.shouldExecute(...)
	maxCreate := tx.CreatedObjectsReplicationLength()

	if maxCreate == 0 {
		t.Fatal("created_objects_replication should be > 0")
	}

	// With max_create_objects>0, the shouldExecute check is bypassed
	shouldSkip := maxCreate == 0 && !dag.shouldExecute(atx, tx)
	if shouldSkip {
		t.Fatal("max_create_objects>0 should force execution on all validators")
	}
}

// TestCommitRoundProcessing tests that committed round transactions are processed.
// Uses the version tracker directly to verify the commit path logic
// without relying on DAG timing.
func TestCommitRoundProcessing(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	objID := Hash{0x10}

	atxBytes := buildTestATX(t, "some_func", nil, []objectRef{{id: objID, version: 0}}, 0)

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Commit quorum is stake-weighted; seed the founder's self-stake as genesis
	// does so the single validator carries the whole capped stake and commits.
	dag.validators.SetSelfStake(validators[0].pubKey, 100)
	freezeGenesis(dag) // freeze the single-validator genesis committee for the anchor path

	dag.SubmitTx(atxBytes)

	// With 1 staked validator, its vertices carry full stake quorum.
	// Wait for vertex production and commit.
	time.Sleep(2 * time.Second)

	if v := dag.tracker.getVersion(objID); v != 1 {
		t.Fatalf("expected version 1 after commit, got %d", v)
	}
}

// TestApplyBatch_EquivocationCreditedOnce verifies a producer that places two
// distinct vertices in the same round of one batch is credited liveness ONCE. The
// store dedups only by vertex hash, so both distinct vertices enter the batch;
// without per-(producer, round) dedup this would double-credit the producer's
// effective_stake x liveness reward share.
func TestApplyBatch_EquivocationCreditedOnce(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()

	// Two distinct vertices from the SAME producer in the SAME round: distinct
	// parents give them distinct hashes, so the store keeps both.
	const round = 7
	h1 := addDagVertex(t, dag, validators[0], round, []Hash{{0x01}})
	h2 := addDagVertex(t, dag, validators[0], round, []Hash{{0x02}})

	if got := len(dag.store.getByRound(round)); got != 2 {
		t.Fatalf("setup: expected 2 distinct vertices in round, got %d", got)
	}

	dag.applyBatch(round, []Hash{h1, h2})

	// epochLength is 0 here, so every round's epoch is 0.
	if got := dag.epochRoundsProduced[0][validators[0].pubKey]; got != 1 {
		t.Fatalf("equivocating producer credited %d rounds, want 1", got)
	}
}

// TestDirectAnchorVerdict_StakeWeighted verifies the commit-side certification
// quorum is stake-weighted: a designated producer's vertex cited at round N+1 by
// only a minority-stake validator does NOT certify, while a single supermajority
// citer does. Replaces the old isRoundCommitted stake-weighting test; the anchor
// rule now owns the commit quorum. Uses two validators at 90%/10% with a loose
// voting cap so the 90% weight is not floored away.
func TestDirectAnchorVerdict_StakeWeighted(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	// votingCap 90% so the equal-share floor (50%) does not clamp the big stake
	// below the 2/3 threshold; this isolates the stake-weighting behavior.
	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithVotingCapMille(900))
	defer dag.Close()

	dag.validators.SetSelfStake(validators[0].pubKey, 90) // big
	dag.validators.SetSelfStake(validators[1].pubKey, 10) // small
	freezeGenesis(dag)                                    // freeze the epoch-0 committee for the anchor path

	// Case 1: the designated producer's round-N vertex is cited at round N+1 only by
	// the SMALL (10%) validator → below the 2/3 stake quorum, so it does NOT certify.
	const r1 = 5
	p1 := designatedProducer(t, dag, validators, r1)
	v1 := addDagVertex(t, dag, p1, r1, nil)
	addDagVertex(t, dag, validators[1], r1+1, []Hash{v1})
	if verdict, _ := dag.directAnchorVerdict(r1); verdict == verdictCertified {
		t.Fatal("certified on a minority-stake (10%) citer, expected not certified")
	}

	// Case 2: the designated producer's vertex is cited at round N+1 by the BIG (90%)
	// validator → supermajority stake, so it certifies with a single citer.
	const r2 = 8
	p2 := designatedProducer(t, dag, validators, r2)
	v2 := addDagVertex(t, dag, p2, r2, nil)
	addDagVertex(t, dag, validators[0], r2+1, []Hash{v2})
	if verdict, _ := dag.directAnchorVerdict(r2); verdict != verdictCertified {
		t.Fatal("not certified with a single supermajority-stake (90%) citer, expected certified")
	}
}

// storeRoundVertex builds a signed vertex for the validator at the round and
// inserts it directly into the DAG store, bypassing parent validation.
func storeRoundVertex(t *testing.T, dag *DAG, v testValidator, round uint64) {
	t.Helper()

	data := buildTestVertex(t, v, round, nil, 1)
	vertex := types.GetRootAsVertex(data, 0)

	var hash Hash
	copy(hash[:], vertex.HashBytes())

	dag.store.add(data, hash, round, v.pubKey)
}

// TestBuildReplicationMap tests replication map extraction from ATX objects.
func TestBuildReplicationMap(t *testing.T) {
	obj1 := Hash{0x01}
	obj2 := Hash{0x02}

	atxBytes := buildTestATXWithObjects(t, "test",
		[]objectRef{{id: obj1, version: 0}, {id: obj2, version: 0}},
		[]testObject{
			{id: obj1, replication: 50},
			{id: obj2, replication: 10},
		},
	)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	m := buildReplicationMap(atx)

	if m[obj1] != 50 {
		t.Fatalf("obj1: expected replication 50, got %d", m[obj1])
	}

	if m[obj2] != 10 {
		t.Fatalf("obj2: expected replication 10, got %d", m[obj2])
	}
}

// TestBuildReplicationMapEmpty tests empty ATX objects vector.
func TestBuildReplicationMapEmpty(t *testing.T) {
	atxBytes := buildTestATX(t, "test", nil, nil, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	m := buildReplicationMap(atx)
	if m != nil {
		t.Fatal("expected nil map for empty objects")
	}
}

// TestCommittedTxOutput tests that committed transactions are emitted to the channel.
func TestCommittedTxOutput(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	// Submit a tx so validator[0] produces it in an early round.
	atxBytes := buildTestATX(t, "some_func", nil, nil, 0)

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Commit quorum is stake-weighted; seed the founder's self-stake as genesis
	// does so the single validator carries full stake quorum and self-commits.
	dag.validators.SetSelfStake(validators[0].pubKey, 100)
	freezeGenesis(dag) // freeze the single-validator genesis committee for the anchor path

	dag.SubmitTx(atxBytes)

	// With 1 staked validator carrying full stake, the DAG self-commits.
	select {
	case committed := <-dag.Committed():
		if committed.Function != "some_func" {
			t.Fatalf("expected function 'some_func', got '%s'", committed.Function)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// TestMaxCreateDomainsDeprecated_NoLongerForcesExecution tests that
// max_create_domains>0 is deprecated: the pod domain write path is retired,
// so it no longer forces execution on non-holders the way it used to (that
// role existed only to let every node observe a pod-driven domain
// registration, which can no longer happen).
func TestMaxCreateDomainsDeprecated_NoLongerForcesExecution(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Not a holder of anything
	dag.isHolder = func(objectID [32]byte, replication uint16) bool {
		return false
	}

	objID := Hash{0x10}

	// Build ATX with max_create_domains=1 (a deprecated header value; real
	// clients always encode zero, but the field stays and must not be trusted).
	atxBytes := buildTestATXWithDomains(t, "test_func", []objectRef{{id: objID, version: 0}}, 1)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	maxDomains := tx.MaxCreateDomains()
	if maxDomains == 0 {
		t.Fatal("max_create_domains should be > 0")
	}

	// max_create_domains>0 no longer bypasses the shouldExecute check: a
	// non-holder that creates no objects skips execution regardless.
	shouldSkip := tx.CreatedObjectsReplicationLength() == 0 && !dag.shouldExecute(atx, tx)
	if !shouldSkip {
		t.Fatal("max_create_domains>0 must no longer force execution on non-holders")
	}
}

// buildTestATXWithDomains creates a test ATX with max_create_domains set.
func buildTestATXWithDomains(t *testing.T, funcName string, mutRefs []objectRef, maxCreateDomains uint16) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	mutVec := buildObjectRefVector(builder, mutRefs, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString(funcName)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddMaxCreateDomains(builder, maxCreateDomains)

	if mutVec != 0 {
		types.TransactionAddMutableRefs(builder, mutVec)
	}

	txOff := types.TransactionEnd(builder)

	// Empty objects and proofs
	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// =============================================================================
// checkRefList Tests (malformed refs vs domain refs)
// =============================================================================

// TestCheckRefList_MalformedIDRejected verifies that a mutable ref with a
// 16-byte ID (malformed standard ref) causes checkAndUpdate to return false.
func TestCheckRefList_MalformedIDRejected(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	// Build a transaction with a malformed 16-byte ID ref
	tx := buildTxWithMalformedRef(t, 16, false)

	if ot.checkAndUpdate(tx) {
		t.Fatal("checkAndUpdate should reject tx with malformed 16-byte object ID")
	}
}

// TestCheckRefList_DomainRefSkipped verifies that a ref with a domain field
// but no ID is treated as a domain ref and skipped (returns true).
func TestCheckRefList_DomainRefSkipped(t *testing.T) {
	db := newTestStorage(t)
	ot := newObjectTracker(db)

	// Build a transaction with a domain ref (has domain, no ID)
	tx := buildTxWithDomainRef(t, "example.com")

	if !ot.checkAndUpdate(tx) {
		t.Fatal("checkAndUpdate should succeed: domain refs should be skipped")
	}
}

// =============================================================================
// Register Validator Tests (via executeTx commit path)
// =============================================================================

// TestHandleRegisterValidator_ViaExecuteTx tests that a register_validator
// transaction submitted through executeTx correctly adds validator to set.
func TestHandleRegisterValidator_ViaExecuteTx(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Create a new validator to register
	newVal := newTestValidator()

	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://new:9090")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	// Verify new validator is NOT in the set yet
	if dag.validators.Contains(newVal.pubKey) {
		t.Fatal("new validator should not be in set before register")
	}

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	// Validator should now be in the set
	if !dag.validators.Contains(newVal.pubKey) {
		t.Fatal("new validator should be in set after register")
	}

	// Verify network info was stored
	info := dag.validators.Get(newVal.pubKey)
	if info == nil {
		t.Fatal("validator info should exist")
	}
	if info.QUICAddr != "quic://new:9090" {
		t.Fatalf("expected quic addr 'quic://new:9090', got '%s'", info.QUICAddr)
	}
}

// TestHandleRegisterValidator_RewardCoinFromArgs checks a register_validator tx
// that carries an explicit reward-coin arg stores it on the validator.
func TestHandleRegisterValidator_RewardCoinFromArgs(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()
	rewardCoin := Hash{0x11, 0x22, 0x33}

	atxBytes := buildRegisterATXWithReward(t, newVal.pubKey, testSystemPod, "quic://r:1", rewardCoin)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	info := dag.validators.Get(newVal.pubKey)
	if info == nil {
		t.Fatal("validator should be registered")
	}
	if info.RewardCoin != rewardCoin {
		t.Fatalf("reward coin = %x, want %x", info.RewardCoin, rewardCoin)
	}
}

// TestHandleRegisterValidator_NoRewardCoinLeavesZero checks that registering
// without a reward-coin arg and without an owned gas coin leaves RewardCoin zero
// (it is filled later by a gas-paying tx or never, in which case the liquid
// reward is skipped with a warning rather than failing the epoch).
func TestHandleRegisterValidator_NoRewardCoinLeavesZero(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()
	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://r:2")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	info := dag.validators.Get(newVal.pubKey)
	if info == nil {
		t.Fatal("validator should be registered")
	}
	if info.RewardCoin != (Hash{}) {
		t.Fatalf("reward coin should be zero (unset), got %x", info.RewardCoin)
	}
}

// TestHandleRegisterValidator_WrongPod tests that register on wrong pod is ignored.
func TestHandleRegisterValidator_WrongPod(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()
	wrongPod := Hash{0xFF, 0xFE, 0xFD}

	atxBytes := buildValidRegisterATX(t, newVal.pubKey, wrongPod, "quic://x:2")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	initialCount := dag.validators.Len()
	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if dag.validators.Len() != initialCount {
		t.Fatal("register on wrong pod should be ignored")
	}
}

// TestHandleRegisterValidator_WrongFunction tests that wrong function name is ignored.
func TestHandleRegisterValidator_WrongFunction(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()

	// Build ATX with right pod but wrong function
	atxBytes := buildSystemPodATX(t, newVal.pubKey, testSystemPod, "wrong_function")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	initialCount := dag.validators.Len()
	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if dag.validators.Len() != initialCount {
		t.Fatal("wrong function name should not register validator")
	}
}

// TestHandleRegisterValidator_InvalidSender tests that sender != 32 bytes is ignored.
func TestHandleRegisterValidator_InvalidSender(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Build ATX with short sender (16 bytes instead of 32)
	atxBytes := buildRegisterATXWithShortSender(t, testSystemPod)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	initialCount := dag.validators.Len()
	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if dag.validators.Len() != initialCount {
		t.Fatal("invalid sender should not register validator")
	}
}

// TestHandleRegisterValidator_DuplicateRegister tests that registering the same
// pubkey twice leaves the validator set unchanged (idempotent).
func TestHandleRegisterValidator_DuplicateRegister(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()

	// Register once
	atx1 := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://x:2")
	dag.executeTx(types.GetRootAsAttestedTransaction(atx1, 0), 5, Hash{}, nil, Hash{})

	countAfterFirst := dag.validators.Len()

	// Register again with same pubkey
	atx2 := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://x:2")
	dag.executeTx(types.GetRootAsAttestedTransaction(atx2, 0), 6, Hash{}, nil, Hash{})

	if dag.validators.Len() != countAfterFirst {
		t.Fatal("duplicate register should not change validator count")
	}
}

// TestHandleRegisterValidator_EpochAdditionsTracked tests that with epochLength > 0,
// new validators are added to epochAdditions.
func TestHandleRegisterValidator_EpochAdditionsTracked(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil,
		WithEpochLength(100),
	)
	defer dag.Close()
	disableTxAuth(dag)

	newVal := newTestValidator()

	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://x:2")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if len(dag.epochAdditions) != 1 {
		t.Fatalf("expected 1 epoch addition, got %d", len(dag.epochAdditions))
	}
	if dag.epochAdditions[0] != newVal.pubKey {
		t.Fatal("epoch addition should be the new validator")
	}
}

// TestHandleRegisterValidator_TriggersTransition tests that when minValidators
// is reached, transitionRound is set.
func TestHandleRegisterValidator_TriggersTransition(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(2)
	mock := &mockBroadcaster{}

	// Set minValidators=3, currently we have 2
	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil,
		WithMinValidators(3),
	)
	defer dag.Close()
	disableTxAuth(dag)

	// Verify transition has not fired yet
	if dag.transitionRound.Load() >= 0 {
		t.Fatal("transition should not have fired yet")
	}

	// Register a third validator to hit minValidators=3
	newVal := newTestValidator()

	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://x:2")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 10, Hash{}, nil, Hash{})

	// Transition should now be set
	if dag.transitionRound.Load() < 0 {
		t.Fatal("transition should have fired when minValidators was reached")
	}
}

// =============================================================================
// Deregister Validator Tests (via executeTx commit path)
// =============================================================================

// TestHandleDeregisterValidator_ViaExecuteTx tests that a deregister_validator
// transaction submitted through executeTx correctly populates pendingRemovals.
func TestHandleDeregisterValidator_ViaExecuteTx(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil,
		WithEpochLength(100),
	)
	defer dag.Close()
	disableTxAuth(dag)

	// Build a deregister_validator ATX from validator[2]
	atxBytes := buildDeregisterATX(t, validators[2].pubKey, testSystemPod)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	// Verify validator[2] is currently active
	if !dag.validators.Contains(validators[2].pubKey) {
		t.Fatal("validator[2] should be in active set before deregister")
	}

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	// Validator should still be active (removal is deferred to epoch)
	if !dag.validators.Contains(validators[2].pubKey) {
		t.Fatal("validator[2] should STILL be active after deregister (deferred to epoch)")
	}

	// But should be in pending removals
	if !dag.pendingRemovals[validators[2].pubKey] {
		t.Fatal("validator[2] should be in pendingRemovals")
	}
}

// TestHandleDeregisterValidator_WrongPod tests that deregister on wrong pod is ignored.
func TestHandleDeregisterValidator_WrongPod(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil,
		WithEpochLength(100),
	)
	defer dag.Close()
	disableTxAuth(dag)

	wrongPod := Hash{0xFF, 0xFE, 0xFD}
	atxBytes := buildDeregisterATX(t, validators[2].pubKey, wrongPod)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if len(dag.pendingRemovals) != 0 {
		t.Fatal("deregister on wrong pod should be ignored")
	}
}

// TestHandleDeregisterValidator_WrongFunction tests that wrong function name is ignored.
func TestHandleDeregisterValidator_WrongFunction(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 0, validators[0].privKey, nil,
		WithEpochLength(100),
	)
	defer dag.Close()
	disableTxAuth(dag)

	// Build ATX with right pod but wrong function
	atxBytes := buildSystemPodATX(t, validators[2].pubKey, testSystemPod, "wrong_function")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	if len(dag.pendingRemovals) != 0 {
		t.Fatal("wrong function name should be ignored")
	}
}

// TestDeregisterThenEpoch_FullPath tests the complete path:
// deregister tx → pendingRemovals → seat lost at the boundary → validator removed at
// the next one.
func TestDeregisterThenEpoch_FullPath(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil,
		WithEpochLength(10),
	)
	defer dag.Close()
	disableTxAuth(dag)

	// Step 1: Submit deregister tx
	atxBytes := buildDeregisterATX(t, validators[3].pubKey, testSystemPod)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	dag.executeTx(atx, 5, Hash{}, nil, Hash{})

	// Verify: still active, in pending
	if !dag.validators.Contains(validators[3].pubKey) {
		t.Fatal("should still be active before epoch")
	}
	if !dag.pendingRemovals[validators[3].pubKey] {
		t.Fatal("should be in pendingRemovals")
	}

	// Step 2: the boundary takes the seat, the next one completes the departure
	dag.transitionEpoch(10)
	if dag.EpochHolders().Contains(validators[3].pubKey) {
		t.Fatal("should be removed from epoch holders after epoch")
	}

	dag.transitionEpoch(20)
	if dag.validators.Contains(validators[3].pubKey) {
		t.Fatal("should be removed from validators once its last epoch is settled")
	}
	if len(dag.pendingRemovals) != 0 {
		t.Fatal("pendingRemovals should be empty after epoch applied it")
	}

	// Verify remaining validators are correct
	if dag.validators.Len() != 3 {
		t.Fatalf("expected 3 validators remaining, got %d", dag.validators.Len())
	}
	for i := 0; i < 3; i++ {
		if !dag.validators.Contains(validators[i].pubKey) {
			t.Errorf("validator[%d] should still be active", i)
		}
	}
}

// =============================================================================
// Fee Deduction Tests (via executeTx commit path)
// =============================================================================

// TestDeductFees_WrongOwner verifies gas_coin owned by different sender is rejected.
func TestDeductFees_WrongOwner(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Setup fee system
	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	wrongOwner := Hash{0x02}
	gasCoinID := Hash{0xCC}

	// Gas coin owned by wrongOwner, not sender
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 100000, wrongOwner, 0))

	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, nil)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	// Fee should be zero (tx rejected before deduction)
	if feeSplit.Total != 0 {
		t.Errorf("expected zero fees for wrong owner, got total=%d", feeSplit.Total)
	}

	// Coin balance should be unchanged
	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance != 100000 {
		t.Errorf("balance should be unchanged: got %d", balance)
	}
}

// TestDeductFees_NotSingleton verifies gas_coin with replication > 0 is rejected.
func TestDeductFees_NotSingleton(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}

	// Gas coin with replication=10 (not a singleton)
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 100000, sender, 10))

	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, nil)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total != 0 {
		t.Errorf("expected zero fees for non-singleton gas coin, got total=%d", feeSplit.Total)
	}
}

// TestDeductFees_CoinNotFound verifies missing gas_coin is rejected.
func TestDeductFees_CoinNotFound(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	// Do NOT add coin to store

	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, nil)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total != 0 {
		t.Errorf("expected zero fees for missing coin, got total=%d", feeSplit.Total)
	}
}

// TestDeductFees_MinGasViolation verifies max_gas < min_gas is rejected.
func TestDeductFees_MinGasViolation(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams() // MinGas=100
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 100000, sender, 0))

	// max_gas=50 < min_gas=100
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 50, nil)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total != 0 {
		t.Errorf("expected zero fees for min_gas violation, got total=%d", feeSplit.Total)
	}

	// Balance unchanged
	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance != 100000 {
		t.Errorf("balance should be unchanged: got %d", balance)
	}
}

// TestDeductFees_InsufficientFunds verifies partial deduction when balance < fee.
func TestDeductFees_InsufficientFunds(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}

	// Low balance: 10 coins (fee will be much higher)
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 10, sender, 0))

	// max_gas=500 with singleton created object → fee = 500*1*1/1 + 1000 = 1500 (default params)
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, []uint16{0})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	// Balance should be drained to 0
	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance != 0 {
		t.Errorf("expected balance 0 after insufficient deduction, got %d", balance)
	}

	// feeSplit.Total should be the calculated fee (not the deducted amount)
	if feeSplit.Total == 0 {
		t.Error("expected non-zero fee total even on insufficient funds")
	}
}

// TestDeductFees_Success verifies successful fee deduction and split.
func TestDeductFees_Success(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 1_000_000, sender, 0))

	// max_gas=500, creating one singleton → ratio=1/1
	// fee = 500*1 + 1000*3/3 = 500 + 1000 = 1500 (with 3 validators)
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, []uint16{0})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total == 0 {
		t.Fatal("expected non-zero fee total")
	}

	// Balance should be reduced
	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance >= 1_000_000 {
		t.Errorf("balance should be reduced, got %d", balance)
	}

	// Verify split components
	if feeSplit.Burned+feeSplit.Epoch != feeSplit.Total {
		t.Errorf("split parts don't sum to total: %d+%d != %d",
			feeSplit.Burned, feeSplit.Epoch, feeSplit.Total)
	}
}

// TestFailedExecutionPoolsStorageFee drives the commit/state seam for a
// created-object transaction whose pod execution fails. deductFees debits the
// full declared fee (consumed + storage) from the gas coin before execution;
// on failure the pod creates no object, so applyCreatedObjects never locks the
// storage portion as a deposit. Every unit that left the coin must therefore be
// pooled into the epoch reward pool (the fees_in_flight term), or the supply
// identity coins_total + total_bonded + deposits + fees_in_flight ==
// total_supply leaks the storage component in the deflationary direction. With
// three validators and StorageFee 1000 the leaked amount is exactly 1000.
func TestFailedExecutionPoolsStorageFee(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)

	// A failing executor stands in for a pod ERR_INSUFFICIENT_BALANCE: state
	// Execute returns before processOutput, so no created object is stored and no
	// storage deposit is locked, exactly as on a real execution failure.
	dag := New(db, vs, &mockBroadcaster{}, testSystemPod, 0, validators[0].privKey,
		&stubExecutor{err: errors.New("ERR_INSUFFICIENT_BALANCE")})
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 1_000_000, sender, 0))

	// One created singleton (replication 0): StorageDeposit(0, 3, 1000, 25) =
	// 1025, comfortably covered by the coin, so deductFees debits the full fee.
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 500, []uint16{0})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	before, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})
	after, _ := readCoinBalance(coinStore.GetObject(gasCoinID))

	debited := before - after

	// Execution failed, so no deposit was locked: every unit debited from the
	// coin must have entered the epoch pool. Any gap is the deflationary leak.
	if feeSplit.Epoch != debited {
		t.Fatalf("failed created-object tx leaked storage from supply: coin debited %d, pooled %d (shortfall %d)",
			debited, feeSplit.Epoch, int64(debited)-int64(feeSplit.Epoch))
	}
}

// TestDeductFees_NoGasCoin_Proceeds verifies that a tx without gas_coin proceeds.
// TestDeductFees_RejectsMissingGasCoin verifies that a transaction whose
// gas_coin is not a 32-byte object reference is rejected (proceed=false).
// Genesis is seeded state and protocol actions are not transactions, so every
// user transaction must reference a funded gas coin.
func TestDeductFees_RejectsMissingGasCoin(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	// ATX without gas_coin.
	atxBytes := buildTestATX(t, "test_func", nil, nil, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	feeSplit, _, proceed := dag.deductFees(tx, atx, validators[0].pubKey)

	if proceed {
		t.Error("expected proceed=false for a tx without a gas coin")
	}

	if feeSplit.Total != 0 {
		t.Errorf("expected empty fee split, got total=%d", feeSplit.Total)
	}
}

// TestDeductFees_RegisterValidatorExempt verifies that a register_validator
// transaction without a gas coin is exempt from the gas-coin requirement: it is
// a network-formation action, and a joining validator has no coin yet.
func TestDeductFees_RegisterValidatorExempt(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &params, nil)

	newVal := newTestValidator()
	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://new:9090")
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	_, _, proceed := dag.deductFees(tx, atx, validators[0].pubKey)

	if !proceed {
		t.Error("expected proceed=true for register_validator without a gas coin")
	}
}

// TestDeductFees_FeesDisabled verifies that executeTx works when fee system is not configured.
func TestDeductFees_FeesDisabled(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)
	// Fee system NOT configured (coinStore=nil, feeParams=nil)

	atxBytes := buildTestATX(t, "test_func", nil, nil, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total != 0 {
		t.Errorf("expected zero fees when fee system disabled, got %d", feeSplit.Total)
	}
}

// =============================================================================
// Mutable Ref Ownership Tests
// =============================================================================

// TestMutableRefOwnership_SenderIsOwner verifies tx proceeds when sender owns mutable refs.
func TestMutableRefOwnership_SenderIsOwner(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	sender := testSender
	objID := Hash{0xAA}
	gasCoin, maxGas := wireOwnershipFees(dag, coinStore, sender)

	// Object owned by sender
	coinStore.SetObject(buildTestCoinObject(objID, 1000, sender, 0))
	dag.tracker.trackObject(objID, 0, 0, 0, keyRootKind, sender)

	atxBytes := buildOwnershipTestATX(t, sender, gasCoin, maxGas, []objectRef{{id: objID, version: 0}})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	select {
	case committed := <-dag.Committed():
		if !committed.Success {
			t.Error("tx should succeed when sender owns mutable ref")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// TestMutableRefOwnership_NonOwnerRejected verifies tx is rejected when sender doesn't own mutable refs.
func TestMutableRefOwnership_NonOwnerRejected(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	sender := testSender
	owner := Hash{0x02}
	objID := Hash{0xAA}
	gasCoin, maxGas := wireOwnershipFees(dag, coinStore, sender)

	// Object owned by different key
	coinStore.SetObject(buildTestCoinObject(objID, 1000, owner, 0))
	dag.tracker.trackObject(objID, 0, 0, 0, keyRootKind, owner)

	atxBytes := buildOwnershipTestATX(t, sender, gasCoin, maxGas, []objectRef{{id: objID, version: 0}})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	select {
	case committed := <-dag.Committed():
		if committed.Success {
			t.Error("tx should fail when sender doesn't own mutable ref")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// TestMutableRefOwnership_ObjectNotFound verifies tx is rejected when mutable ref object doesn't exist.
func TestMutableRefOwnership_ObjectNotFound(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	sender := testSender
	objID := Hash{0xAA}
	gasCoin, maxGas := wireOwnershipFees(dag, coinStore, sender)

	// Object NOT in store — but version 0 is default so tracker passes

	atxBytes := buildOwnershipTestATX(t, sender, gasCoin, maxGas, []objectRef{{id: objID, version: 0}})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	select {
	case committed := <-dag.Committed():
		if committed.Success {
			t.Error("tx should fail when mutable ref object not found")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// TestMutableRefOwnership_NoMutableRefs verifies tx with no mutable refs passes ownership check.
func TestMutableRefOwnership_NoMutableRefs(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	sender := testSender
	gasCoin, maxGas := wireOwnershipFees(dag, coinStore, sender)

	atxBytes := buildOwnershipTestATX(t, sender, gasCoin, maxGas, nil)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	select {
	case committed := <-dag.Committed():
		if !committed.Success {
			t.Error("tx with no mutable refs should succeed")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// TestMutableRefOwnership_MultipleRefs verifies all mutable refs must be owned by sender.
func TestMutableRefOwnership_MultipleRefs(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	sender := testSender
	other := Hash{0x02}
	obj1 := Hash{0xAA}
	obj2 := Hash{0xBB}
	gasCoin, maxGas := wireOwnershipFees(dag, coinStore, sender)

	// First object owned by sender, second by someone else
	coinStore.SetObject(buildTestCoinObject(obj1, 1000, sender, 0))
	coinStore.SetObject(buildTestCoinObject(obj2, 1000, other, 0))
	dag.tracker.trackObject(obj1, 0, 0, 0, keyRootKind, sender)
	dag.tracker.trackObject(obj2, 0, 0, 0, keyRootKind, other)

	refs := []objectRef{
		{id: obj1, version: 0},
		{id: obj2, version: 0},
	}

	atxBytes := buildOwnershipTestATX(t, sender, gasCoin, maxGas, refs)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	select {
	case committed := <-dag.Committed():
		if committed.Success {
			t.Error("tx should fail when any mutable ref is not owned by sender")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for committed tx")
	}
}

// =============================================================================
// Min Gas Boundary Tests
// =============================================================================

// TestDeductFees_MinGasExact verifies max_gas = MinGas (100) proceeds.
func TestDeductFees_MinGasExact(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams() // MinGas=100
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 1_000_000, sender, 0))

	// max_gas=100 == MinGas → should pass
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 100, []uint16{0})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total == 0 {
		t.Error("expected non-zero fee for max_gas=MinGas")
	}

	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance >= 1_000_000 {
		t.Errorf("balance should be reduced, got %d", balance)
	}
}

// TestDeductFees_MinGasAbove verifies max_gas = MinGas+1 proceeds.
func TestDeductFees_MinGasAbove(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(3)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 0, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	coinStore := newMockCoinStore()
	params := DefaultFeeParams() // MinGas=100
	dag.SetFeeSystem(coinStore, &params, nil)

	sender := testSender
	gasCoinID := Hash{0xCC}
	coinStore.SetObject(buildTestCoinObject(gasCoinID, 1_000_000, sender, 0))

	// max_gas=101 > MinGas → should pass
	atxBytes := buildFeeTestATX(t, sender, gasCoinID, 101, []uint16{0})
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	feeSplit := dag.executeTx(atx, 1, validators[0].pubKey, nil, Hash{})

	if feeSplit.Total == 0 {
		t.Error("expected non-zero fee for max_gas=MinGas+1")
	}

	balance, _ := readCoinBalance(coinStore.GetObject(gasCoinID))
	if balance >= 1_000_000 {
		t.Errorf("balance should be reduced, got %d", balance)
	}
}

// =============================================================================
// BLS Proof Skip Tests
// =============================================================================

// TestExecuteTx_ZeroProofs_SkipsVerifier verifies ATX with 0 proofs skips BLS verification.
func TestExecuteTx_ZeroProofs_SkipsVerifier(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)

	// Set verifier that would fatal if called
	dag.SetATXProofVerifier(func(atx *types.AttestedTransaction, commitRound uint64) error {
		t.Fatal("verifier should not be called for 0 proofs")
		return nil
	})

	// Build ATX with 0 proofs
	atxBytes := buildTestATX(t, "test_func", nil, nil, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 0, Hash{}, nil, Hash{})
	// If we reach here without fatal, the verifier was correctly skipped
}

// TestExecuteTx_NilVerifier verifies tx succeeds when verifyATXProofs is nil.
func TestExecuteTx_NilVerifier(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(1)
	mock := &mockBroadcaster{}

	dag := New(db, vs, mock, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()
	disableTxAuth(dag)
	// verifyATXProofs is nil by default

	atxBytes := buildTestATX(t, "test_func", nil, nil, 0)
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)

	dag.executeTx(atx, 0, Hash{}, nil, Hash{})

	// Tx should succeed: emitted to committed channel
	select {
	case committed := <-dag.Committed():
		if committed.Function != "test_func" {
			t.Errorf("expected function 'test_func', got '%s'", committed.Function)
		}
		if !committed.Success {
			t.Error("expected success=true when verifier is nil")
		}
	default:
		t.Fatal("expected committed tx on channel")
	}
}

// buildOwnershipTestATX creates a test ATX with a sender, optional mutable
// refs, and a gas coin: mustFeeParams forbids a DAG with no fee parameters
// wired, so these ownership tests now run against a real fee schedule
// (wireOwnershipFees) and must carry the gas coin it structurally requires.
func buildOwnershipTestATX(t *testing.T, sender, gasCoin Hash, maxGas uint64, mutRefs []objectRef) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	mutVec := buildObjectRefVector(builder, mutRefs, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString("test_func")
	gasCoinVec := builder.CreateByteVector(gasCoin[:])

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddMaxGas(builder, maxGas)
	types.TransactionAddGasCoin(builder, gasCoinVec)
	if mutVec != 0 {
		types.TransactionAddMutableRefs(builder, mutVec)
	}
	txOff := types.TransactionEnd(builder)

	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// wireOwnershipFees wires a real fee system (mustFeeParams forbids a DAG built
// with none) and funds a gas coin for owner, distinct from whatever objects
// the test is checking ownership on, so fee deduction never interferes with
// the ownership verdict under test. Returns the gas coin ID and a max_gas
// comfortably above DefaultFeeParams' MinGas.
func wireOwnershipFees(dag *DAG, coinStore *mockCoinStore, owner Hash) (gasCoin Hash, maxGas uint64) {
	feeParams := DefaultFeeParams()
	dag.SetFeeSystem(coinStore, &feeParams, nil)

	gasCoin = Hash{0xFE}
	coinStore.SetObject(buildTestCoinObject(gasCoin, 1_000_000, owner, 0))

	return gasCoin, 1000
}

// buildFeeTestATX creates a test ATX with sender, gas_coin, max_gas, and optional created objects.
func buildFeeTestATX(t *testing.T, sender Hash, gasCoin Hash, maxGas uint64, createdReps []uint16) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString("test_func")
	gasCoinVec := builder.CreateByteVector(gasCoin[:])

	var corVec flatbuffers.UOffsetT
	if len(createdReps) > 0 {
		types.TransactionStartCreatedObjectsReplicationVector(builder, len(createdReps))
		for j := len(createdReps) - 1; j >= 0; j-- {
			builder.PrependUint16(createdReps[j])
		}
		corVec = builder.EndVector(len(createdReps))
	}

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddMaxGas(builder, maxGas)
	types.TransactionAddGasCoin(builder, gasCoinVec)
	if corVec != 0 {
		types.TransactionAddCreatedObjectsReplication(builder, corVec)
	}
	txOff := types.TransactionEnd(builder)

	// Empty objects and proofs
	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// =============================================================================
// Test Helpers
// =============================================================================

// objectRef represents an object reference (ID + version).
type objectRef struct {
	id      Hash
	version uint64
}

// testObject represents an object with replication for ATX building.
type testObject struct {
	id          Hash
	replication uint16
}

// buildObjectRefVector builds an ObjectRef vector in the builder.
func buildObjectRefVector(builder *flatbuffers.Builder, refs []objectRef, mutable bool) flatbuffers.UOffsetT {
	if len(refs) == 0 {
		return 0
	}

	offsets := make([]flatbuffers.UOffsetT, len(refs))
	for i, ref := range refs {
		idVec := builder.CreateByteVector(ref.id[:])
		types.ObjectRefStart(builder)
		types.ObjectRefAddId(builder, idVec)
		types.ObjectRefAddVersion(builder, ref.version)
		offsets[i] = types.ObjectRefEnd(builder)
	}

	if mutable {
		types.TransactionStartMutableRefsVector(builder, len(offsets))
	} else {
		types.TransactionStartReadRefsVector(builder, len(offsets))
	}
	for i := len(offsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(offsets[i])
	}

	return builder.EndVector(len(offsets))
}

// buildTxWithMutables creates a Transaction with ReadRefs and MutableRefs.
func buildTxWithMutables(t *testing.T, readRefs []objectRef, mutRefs []objectRef) *types.Transaction {
	t.Helper()

	builder := flatbuffers.NewBuilder(512)

	readVec := buildObjectRefVector(builder, readRefs, false)
	mutVec := buildObjectRefVector(builder, mutRefs, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcName := builder.CreateString("test")

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcName)

	if readVec != 0 {
		types.TransactionAddReadRefs(builder, readVec)
	}
	if mutVec != 0 {
		types.TransactionAddMutableRefs(builder, mutVec)
	}

	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}

// buildTestATX creates a test AttestedTransaction with given function, read/mutable refs.
func buildTestATX(t *testing.T, funcName string, readRefs []objectRef, mutRefs []objectRef, numCreatedObjects uint16) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	readVec := buildObjectRefVector(builder, readRefs, false)
	mutVec := buildObjectRefVector(builder, mutRefs, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString(funcName)

	var corVec flatbuffers.UOffsetT
	if numCreatedObjects > 0 {
		types.TransactionStartCreatedObjectsReplicationVector(builder, int(numCreatedObjects))
		for j := uint16(0); j < numCreatedObjects; j++ {
			builder.PrependUint16(0)
		}
		corVec = builder.EndVector(int(numCreatedObjects))
	}

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	if corVec != 0 {
		types.TransactionAddCreatedObjectsReplication(builder, corVec)
	}

	if readVec != 0 {
		types.TransactionAddReadRefs(builder, readVec)
	}
	if mutVec != 0 {
		types.TransactionAddMutableRefs(builder, mutVec)
	}

	txOff := types.TransactionEnd(builder)

	// Empty objects and proofs
	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// buildTestATXWithObjects creates a test ATX with objects in the Objects vector.
func buildTestATXWithObjects(t *testing.T, funcName string, mutRefs []objectRef, objects []testObject) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(2048)

	mutVec := buildObjectRefVector(builder, mutRefs, true)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcNameOff := builder.CreateString(funcName)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)

	if mutVec != 0 {
		types.TransactionAddMutableRefs(builder, mutVec)
	}

	txOff := types.TransactionEnd(builder)

	// Build objects
	objOffsets := make([]flatbuffers.UOffsetT, len(objects))
	for i, obj := range objects {
		idVec := builder.CreateByteVector(obj.id[:])
		ownerVec := builder.CreateByteVector(make([]byte, 32))
		contentVec := builder.CreateByteVector([]byte("test"))

		types.ObjectStart(builder)
		types.ObjectAddId(builder, idVec)
		types.ObjectAddVersion(builder, 0)
		types.ObjectAddOwner(builder, ownerVec)
		types.ObjectAddReplication(builder, obj.replication)
		types.ObjectAddContent(builder, contentVec)
		objOffsets[i] = types.ObjectEnd(builder)
	}

	types.AttestedTransactionStartObjectsVector(builder, len(objOffsets))
	for i := len(objOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(objOffsets[i])
	}
	objVec := builder.EndVector(len(objOffsets))

	proofOffsets := make([]flatbuffers.UOffsetT, len(objects))
	for i, obj := range objects {
		proofOffsets[i] = buildProof(builder, obj.id, nil)
	}

	types.AttestedTransactionStartProofsVector(builder, len(proofOffsets))
	for i := len(proofOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(proofOffsets[i])
	}
	prfVec := builder.EndVector(len(proofOffsets))

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// buildTestVertexWithTx creates a signed vertex containing an ATX.
func buildTestVertexWithTx(t *testing.T, v testValidator, round uint64, parents []Hash, epoch uint64, atxBytes []byte) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(4096)

	// Build the ATX inside vertex
	atxOffset := rebuildATXInBuilder(builder, atxBytes)

	// Build parents
	parentOffsets := make([]flatbuffers.UOffsetT, len(parents))
	for i, p := range parents {
		hVec := builder.CreateByteVector(p[:])
		pVec := builder.CreateByteVector(make([]byte, 32))

		types.VertexLinkStart(builder)
		types.VertexLinkAddHash(builder, hVec)
		types.VertexLinkAddProducer(builder, pVec)
		parentOffsets[i] = types.VertexLinkEnd(builder)
	}

	types.VertexStartParentsVector(builder, len(parentOffsets))
	for i := len(parentOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(parentOffsets[i])
	}
	parentsVec := builder.EndVector(len(parentOffsets))

	// Tx vector with one entry
	types.VertexStartTransactionsVector(builder, 1)
	builder.PrependUOffsetT(atxOffset)
	txsVec := builder.EndVector(1)

	producerVec := builder.CreateByteVector(v.pubKey[:])

	// Build unsigned first for hash
	types.VertexStart(builder)
	types.VertexAddRound(builder, round)
	types.VertexAddProducer(builder, producerVec)
	types.VertexAddParents(builder, parentsVec)
	types.VertexAddTransactions(builder, txsVec)
	types.VertexAddEpoch(builder, epoch)
	vertexOff := types.VertexEnd(builder)
	builder.Finish(vertexOff)

	unsigned := builder.FinishedBytes()
	hash, bodyHash := vertexIdentity(types.GetRootAsVertex(unsigned, 0))
	sig := ed25519.Sign(v.privKey, hash[:])

	// Rebuild with hash, body hash and signature
	builder.Reset()

	atxOffset = rebuildATXInBuilder(builder, atxBytes)

	parentOffsets = make([]flatbuffers.UOffsetT, len(parents))
	for i, p := range parents {
		hVec := builder.CreateByteVector(p[:])
		pVec := builder.CreateByteVector(make([]byte, 32))

		types.VertexLinkStart(builder)
		types.VertexLinkAddHash(builder, hVec)
		types.VertexLinkAddProducer(builder, pVec)
		parentOffsets[i] = types.VertexLinkEnd(builder)
	}

	types.VertexStartParentsVector(builder, len(parentOffsets))
	for i := len(parentOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(parentOffsets[i])
	}
	parentsVec = builder.EndVector(len(parentOffsets))

	types.VertexStartTransactionsVector(builder, 1)
	builder.PrependUOffsetT(atxOffset)
	txsVec = builder.EndVector(1)

	hashVec := builder.CreateByteVector(hash[:])
	bodyHashVec := builder.CreateByteVector(bodyHash[:])
	sigVec := builder.CreateByteVector(sig)
	producerVec = builder.CreateByteVector(v.pubKey[:])

	types.VertexStart(builder)
	types.VertexAddHash(builder, hashVec)
	types.VertexAddRound(builder, round)
	types.VertexAddProducer(builder, producerVec)
	types.VertexAddSignature(builder, sigVec)
	types.VertexAddParents(builder, parentsVec)
	types.VertexAddTransactions(builder, txsVec)
	types.VertexAddEpoch(builder, epoch)
	types.VertexAddBodyHash(builder, bodyHashVec)
	vertexOff = types.VertexEnd(builder)

	builder.Finish(vertexOff)

	return builder.FinishedBytes()
}

// rebuildATXInBuilder parses an ATX and rebuilds it in the given builder.
func rebuildATXInBuilder(builder *flatbuffers.Builder, atxBytes []byte) flatbuffers.UOffsetT {
	atx := types.GetRootAsAttestedTransaction(atxBytes, 0)
	tx := atx.Transaction(nil)

	// Rebuild Transaction using genesis helper
	var txOff flatbuffers.UOffsetT
	if tx != nil {
		txOff = genesis.RebuildTxInBuilder(builder, tx)
	}

	// Rebuild objects
	objOffsets := make([]flatbuffers.UOffsetT, atx.ObjectsLength())
	for i := 0; i < atx.ObjectsLength(); i++ {
		var obj types.Object
		atx.Objects(&obj, i)

		idV := builder.CreateByteVector(obj.IdBytes())
		ownerV := builder.CreateByteVector(obj.OwnerBytes())
		contentV := builder.CreateByteVector(obj.ContentBytes())

		types.ObjectStart(builder)
		types.ObjectAddId(builder, idV)
		types.ObjectAddVersion(builder, obj.Version())
		types.ObjectAddOwner(builder, ownerV)
		types.ObjectAddReplication(builder, obj.Replication())
		types.ObjectAddContent(builder, contentV)
		types.ObjectAddFees(builder, obj.Fees())
		objOffsets[i] = types.ObjectEnd(builder)
	}

	types.AttestedTransactionStartObjectsVector(builder, len(objOffsets))
	for i := len(objOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(objOffsets[i])
	}
	objVec := builder.EndVector(len(objOffsets))

	// Rebuild proofs
	proofOffsets := make([]flatbuffers.UOffsetT, atx.ProofsLength())
	for i := 0; i < atx.ProofsLength(); i++ {
		var proof types.QuorumProof
		atx.Proofs(&proof, i)

		objIdV := builder.CreateByteVector(proof.ObjectIdBytes())
		blsV := builder.CreateByteVector(proof.BlsSignatureBytes())
		bmpV := builder.CreateByteVector(proof.SignerBitmapBytes())

		types.QuorumProofStart(builder)
		types.QuorumProofAddObjectId(builder, objIdV)
		types.QuorumProofAddBlsSignature(builder, blsV)
		types.QuorumProofAddSignerBitmap(builder, bmpV)
		proofOffsets[i] = types.QuorumProofEnd(builder)
	}

	types.AttestedTransactionStartProofsVector(builder, len(proofOffsets))
	for i := len(proofOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(proofOffsets[i])
	}
	prfVec := builder.EndVector(len(proofOffsets))

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)

	return types.AttestedTransactionEnd(builder)
}

// buildDeregisterATX creates a deregister_validator ATX from the given sender on the given pod.
func buildDeregisterATX(t *testing.T, sender Hash, pod Hash) []byte {
	t.Helper()
	return buildSystemPodATX(t, sender, pod, "deregister_validator")
}

// buildSystemPodATX creates an ATX with specific sender, pod, and function name.
// Used for testing system pod functions (register/deregister validator).
func buildSystemPodATX(t *testing.T, sender Hash, pod Hash, funcName string) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(512)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(pod[:])
	funcNameOff := builder.CreateString(funcName)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	txOff := types.TransactionEnd(builder)

	// Empty objects and proofs
	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// testRegistrationBLSKey returns the BLS key pair a test registration from sender
// proves possession of. It is derived from the sender bytes so the same sender
// always claims the same key, mirroring a real validator whose BLS key comes from
// its Ed25519 seed.
func testRegistrationBLSKey(t *testing.T, sender Hash) *attest.BLSKeyPair {
	t.Helper()

	key, err := attest.GenerateBLSKeyFromSeed(sender[:])
	if err != nil {
		t.Fatalf("derive registration BLS key: %v", err)
	}

	return key
}

// buildValidRegisterATX creates the register_validator ATX an honest validator
// submits: a BLS key accompanied by a valid proof of possession bound to the
// sender.
func buildValidRegisterATX(t *testing.T, sender Hash, pod Hash, quicAddr string) []byte {
	t.Helper()

	key := testRegistrationBLSKey(t, sender)

	return buildRegisterATX(t, sender, pod, quicAddr, key.PublicKeyBytes(), key.ProveKeyPossession(sender))
}

// buildRegisterATX creates a register_validator ATX with a QUIC address, a BLS
// key and its proof of possession, both exactly as given so a test can build a
// registration that fails to prove what it claims. It declares the smallest gas
// budget a transaction may have.
func buildRegisterATX(t *testing.T, sender Hash, pod Hash, quicAddr string, blsPubkey, pop []byte) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	// Encode args in Borsh format (same as genesis.encodeRegisterValidatorArgs)
	args := encodeRegisterValidatorArgsBorsh([]byte(quicAddr), blsPubkey, pop)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(pod[:])
	funcNameOff := builder.CreateString("register_validator")
	argsVec := builder.CreateByteVector(args)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddArgs(builder, argsVec)
	types.TransactionAddMaxGas(builder, DefaultFeeParams().MinGas)
	txOff := types.TransactionEnd(builder)

	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// encodeRegisterValidatorArgsBorsh encodes register_validator args in Borsh format.
// Format: u32 len + quic bytes + u32 len + bls bytes + u32 len + pop bytes
func encodeRegisterValidatorArgsBorsh(quicAddr, blsPubkey, pop []byte) []byte {
	buf := make([]byte, 0, 4+len(quicAddr)+4+len(blsPubkey)+4+len(pop))
	lenBuf := make([]byte, 4)

	for _, field := range [][]byte{quicAddr, blsPubkey, pop} {
		binary.LittleEndian.PutUint32(lenBuf, uint32(len(field)))
		buf = append(buf, lenBuf...)
		buf = append(buf, field...)
	}

	return buf
}

// buildRegisterATXWithReward creates a register_validator ATX that also carries
// an explicit reward-coin arg (a trailing Borsh Vec<u8> after the proof of
// possession).
func buildRegisterATXWithReward(t *testing.T, sender Hash, pod Hash, quicAddr string, rewardCoin Hash) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(1024)

	key := testRegistrationBLSKey(t, sender)
	args := encodeRegisterValidatorArgsBorsh([]byte(quicAddr), key.PublicKeyBytes(), key.ProveKeyPossession(sender))
	lenBuf := make([]byte, 4)
	binary.LittleEndian.PutUint32(lenBuf, uint32(len(rewardCoin)))
	args = append(args, lenBuf...)
	args = append(args, rewardCoin[:]...)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(sender[:])
	podVec := builder.CreateByteVector(pod[:])
	funcNameOff := builder.CreateString("register_validator")
	argsVec := builder.CreateByteVector(args)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddArgs(builder, argsVec)
	txOff := types.TransactionEnd(builder)

	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)
	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// buildRegisterATXWithShortSender creates a register_validator ATX with a 16-byte sender.
func buildRegisterATXWithShortSender(t *testing.T, pod Hash) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(512)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(make([]byte, 16)) // short sender
	podVec := builder.CreateByteVector(pod[:])
	funcNameOff := builder.CreateString("register_validator")

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	txOff := types.TransactionEnd(builder)

	types.AttestedTransactionStartObjectsVector(builder, 0)
	objVec := builder.EndVector(0)

	types.AttestedTransactionStartProofsVector(builder, 0)
	prfVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, prfVec)
	atxOff := types.AttestedTransactionEnd(builder)

	builder.Finish(atxOff)

	return builder.FinishedBytes()
}

// buildTxWithMalformedRef creates a Transaction with a mutable ref that has a non-32-byte ID.
func buildTxWithMalformedRef(t *testing.T, idLen int, isDomain bool) *types.Transaction {
	t.Helper()

	builder := flatbuffers.NewBuilder(512)

	// Build a single mutable ref with a malformed ID
	malformedID := make([]byte, idLen)
	for i := range malformedID {
		malformedID[i] = 0xAA
	}

	idVec := builder.CreateByteVector(malformedID)
	types.ObjectRefStart(builder)
	types.ObjectRefAddId(builder, idVec)
	types.ObjectRefAddVersion(builder, 0)
	refOff := types.ObjectRefEnd(builder)

	types.TransactionStartMutableRefsVector(builder, 1)
	builder.PrependUOffsetT(refOff)
	mutVec := builder.EndVector(1)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcName := builder.CreateString("test")

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcName)
	types.TransactionAddMutableRefs(builder, mutVec)
	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}

// buildTxWithDomainRef creates a Transaction with a mutable ref that has a domain field but no ID.
func buildTxWithDomainRef(t *testing.T, domain string) *types.Transaction {
	t.Helper()

	builder := flatbuffers.NewBuilder(512)

	// Build a domain ref: has domain field, no ID
	domainVec := builder.CreateByteVector([]byte(domain))
	types.ObjectRefStart(builder)
	types.ObjectRefAddDomain(builder, domainVec)
	types.ObjectRefAddVersion(builder, 0)
	refOff := types.ObjectRefEnd(builder)

	types.TransactionStartMutableRefsVector(builder, 1)
	builder.PrependUOffsetT(refOff)
	mutVec := builder.EndVector(1)

	hashVec := builder.CreateByteVector(make([]byte, 32))
	senderVec := builder.CreateByteVector(testSender[:])
	podVec := builder.CreateByteVector(make([]byte, 32))
	funcName := builder.CreateString("test")

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcName)
	types.TransactionAddMutableRefs(builder, mutVec)
	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}
