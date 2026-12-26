package sync

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// createTestStorage creates a temporary storage for testing.
func createTestStorage(t *testing.T) (*storage.Storage, func()) {
	t.Helper()

	dir, err := os.MkdirTemp("", "sync_test_*")
	if err != nil {
		t.Fatalf("create temp dir: %v", err)
	}

	db, err := storage.New(filepath.Join(dir, "db"))
	if err != nil {
		os.RemoveAll(dir)
		t.Fatalf("create storage: %v", err)
	}

	cleanup := func() {
		db.Close()
		os.RemoveAll(dir)
	}

	return db, cleanup
}

// buildTestObject creates a FlatBuffers Object for testing.
func buildTestObject(id [32]byte, version uint64, content []byte) []byte {
	return buildTestObjectWithReplication(id, version, content, 0)
}

// buildTestObjectWithReplication creates a FlatBuffers Object with a specific replication factor.
func buildTestObjectWithReplication(id [32]byte, version uint64, content []byte, replication uint16) []byte {
	builder := flatbuffers.NewBuilder(256)

	idOffset := builder.CreateByteVector(id[:])
	ownerOffset := builder.CreateByteVector(make([]byte, 32))
	contentOffset := builder.CreateByteVector(content)

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idOffset)
	types.ObjectAddVersion(builder, version)
	types.ObjectAddOwner(builder, ownerOffset)
	types.ObjectAddReplication(builder, replication)
	types.ObjectAddContent(builder, contentOffset)
	offset := types.ObjectEnd(builder)
	builder.Finish(offset)

	return builder.FinishedBytes()
}

func TestCreateSnapshot_EmptyStorage(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	data, err := CreateSnapshot(db, 0, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	if snapshot.Version() != snapshotVersion {
		t.Errorf("version = %d, want %d", snapshot.Version(), snapshotVersion)
	}

	if snapshot.LastCommittedRound() != 0 {
		t.Errorf("lastCommittedRound = %d, want 0", snapshot.LastCommittedRound())
	}

	if snapshot.ObjectsLength() != 0 {
		t.Errorf("objects length = %d, want 0", snapshot.ObjectsLength())
	}

	if snapshot.ChecksumLength() != 32 {
		t.Errorf("checksum length = %d, want 32", snapshot.ChecksumLength())
	}
}

func TestCreateSnapshot_WithObjects(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Create test objects
	id1 := [32]byte{1}
	id2 := [32]byte{2}
	obj1 := buildTestObject(id1, 1, []byte("content1"))
	obj2 := buildTestObject(id2, 2, []byte("content2"))

	// Store objects
	if err := db.Set(state.ObjectKey(id1), obj1); err != nil {
		t.Fatalf("store obj1: %v", err)
	}
	if err := db.Set(state.ObjectKey(id2), obj2); err != nil {
		t.Fatalf("store obj2: %v", err)
	}

	data, err := CreateSnapshot(db, 42, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	if snapshot.LastCommittedRound() != 42 {
		t.Errorf("lastCommittedRound = %d, want 42", snapshot.LastCommittedRound())
	}

	if snapshot.ObjectsLength() != 2 {
		t.Errorf("objects length = %d, want 2", snapshot.ObjectsLength())
	}
}

func TestCreateSnapshot_IgnoresConsensusData(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Store an object
	id := [32]byte{1}
	obj := buildTestObject(id, 1, []byte("content"))
	if err := db.Set(state.ObjectKey(id), obj); err != nil {
		t.Fatalf("store obj: %v", err)
	}

	// Store consensus data (should be ignored)
	if err := db.Set([]byte("v:somehash"), []byte("vertex")); err != nil {
		t.Fatalf("store vertex: %v", err)
	}
	if err := db.Set([]byte("r:00000001:hash"), []byte("round")); err != nil {
		t.Fatalf("store round: %v", err)
	}
	if err := db.Set([]byte("m:latestRound"), []byte{0, 0, 0, 0, 0, 0, 0, 1}); err != nil {
		t.Fatalf("store meta: %v", err)
	}

	data, err := CreateSnapshot(db, 0, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	// Should only have the 1 object, not the consensus data
	if snapshot.ObjectsLength() != 1 {
		t.Errorf("objects length = %d, want 1 (consensus data should be ignored)", snapshot.ObjectsLength())
	}
}

func TestCompressDecompress_Roundtrip(t *testing.T) {
	original := []byte("test data for compression roundtrip")

	compressed, err := CompressSnapshot(original)
	if err != nil {
		t.Fatalf("CompressSnapshot: %v", err)
	}

	decompressed, err := DecompressSnapshot(compressed)
	if err != nil {
		t.Fatalf("DecompressSnapshot: %v", err)
	}

	if !bytes.Equal(original, decompressed) {
		t.Errorf("roundtrip failed: got %q, want %q", decompressed, original)
	}
}

func TestCompressSnapshot_Reduces_Size(t *testing.T) {
	// Create repetitive data that compresses well
	original := bytes.Repeat([]byte("abcdefghij"), 1000)

	compressed, err := CompressSnapshot(original)
	if err != nil {
		t.Fatalf("CompressSnapshot: %v", err)
	}

	if len(compressed) >= len(original) {
		t.Errorf("compression did not reduce size: %d >= %d", len(compressed), len(original))
	}
}

func TestApplySnapshot_EmptySnapshot(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Create empty snapshot
	data, err := CreateSnapshot(db, 5, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Apply to a new storage
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if snapshot.LastCommittedRound() != 5 {
		t.Errorf("lastCommittedRound = %d, want 5", snapshot.LastCommittedRound())
	}
}

func TestApplySnapshot_WithObjects(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Create and store objects
	id1 := [32]byte{1}
	id2 := [32]byte{2}
	obj1 := buildTestObject(id1, 1, []byte("content1"))
	obj2 := buildTestObject(id2, 2, []byte("content2"))

	if err := db.Set(state.ObjectKey(id1), obj1); err != nil {
		t.Fatalf("store obj1: %v", err)
	}
	if err := db.Set(state.ObjectKey(id2), obj2); err != nil {
		t.Fatalf("store obj2: %v", err)
	}

	// Create snapshot
	data, err := CreateSnapshot(db, 100, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Apply to a new storage
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if snapshot.ObjectsLength() != 2 {
		t.Errorf("objects length = %d, want 2", snapshot.ObjectsLength())
	}

	// Verify objects were written to storage
	retrieved1, err := db2.Get(state.ObjectKey(id1))
	if err != nil {
		t.Fatalf("get obj1: %v", err)
	}
	if !bytes.Equal(retrieved1, obj1) {
		t.Errorf("obj1 mismatch")
	}

	retrieved2, err := db2.Get(state.ObjectKey(id2))
	if err != nil {
		t.Fatalf("get obj2: %v", err)
	}
	if !bytes.Equal(retrieved2, obj2) {
		t.Errorf("obj2 mismatch")
	}
}

func TestChecksumVerification_Valid(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	id := [32]byte{42}
	obj := buildTestObject(id, 1, []byte("test content"))
	if err := db.Set(state.ObjectKey(id), obj); err != nil {
		t.Fatalf("store obj: %v", err)
	}

	data, err := CreateSnapshot(db, 10, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Apply should succeed with valid checksum
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	_, err = ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot with valid checksum should succeed: %v", err)
	}
}

// TestSnapshot_VertexCommittedFlagRoundtrip is the C-1 wire assertion: the
// per-vertex committed flag survives a CreateSnapshot -> ExtractVertices round-trip
// unchanged, so a joiner marks exactly the vertices the source had committed. If the
// flag were dropped, a joiner would either re-apply committed history or (as the
// round-grain cut did) mark uncommitted anchor siblings committed without effects.
func TestSnapshot_VertexCommittedFlagRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	vertices := []consensus.VertexEntry{
		{Round: 3, Data: []byte("committed-vertex"), Committed: true},
		{Round: 4, Data: []byte("inflight-vertex"), Committed: false},
	}

	data, err := CreateSnapshot(db, 3, nil, vertices, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snap := types.GetRootAsSnapshot(data, 0)
	got := ExtractVertices(snap)
	if len(got) != 2 {
		t.Fatalf("extracted %d vertices, want 2", len(got))
	}

	committedByRound := map[uint64]bool{}
	for _, v := range got {
		committedByRound[v.Round] = v.Committed
	}

	if !committedByRound[3] {
		t.Error("round-3 vertex lost its committed flag across the round-trip")
	}
	if committedByRound[4] {
		t.Error("round-4 in-flight vertex must not be marked committed across the round-trip")
	}
}

// TestSnapshot_TotalSupplyRoundtrip confirms total_supply survives a snapshot
// round-trip and is covered by the checksum (tampering it fails verification).
func TestSnapshot_TotalSupplyRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	data, err := CreateSnapshot(db, 7, nil, nil, nil, nil, 12345, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if got := snapshot.TotalSupply(); got != 12345 {
		t.Errorf("restored total_supply: got %d, want 12345", got)
	}

	// Tamper the total_supply field in place; the checksum must catch it.
	tampered := make([]byte, len(data))
	copy(tampered, data)
	tamperedSnap := types.GetRootAsSnapshot(tampered, 0)
	if !tamperedSnap.MutateTotalSupply(99999) {
		t.Fatal("MutateTotalSupply failed")
	}

	if _, err := ApplySnapshot(db2, tampered); err == nil {
		t.Fatal("ApplySnapshot must fail when total_supply is tampered (not checksum-covered)")
	}
}

// TestSnapshot_CoinsTotalRoundtrip confirms coins_total survives a snapshot
// round-trip, independently of total_supply, and is covered by the checksum
// (tampering it fails verification).
func TestSnapshot_CoinsTotalRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	data, err := CreateSnapshot(db, 7, nil, nil, nil, nil, 12345, 6789, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if got := snapshot.CoinsTotal(); got != 6789 {
		t.Errorf("restored coins_total: got %d, want 6789", got)
	}
	if got := snapshot.TotalSupply(); got != 12345 {
		t.Errorf("restored total_supply: got %d, want 12345 (must not collide with coins_total)", got)
	}

	// Tamper the coins_total field in place; the checksum must catch it.
	tampered := make([]byte, len(data))
	copy(tampered, data)
	tamperedSnap := types.GetRootAsSnapshot(tampered, 0)
	if !tamperedSnap.MutateCoinsTotal(99999) {
		t.Fatal("MutateCoinsTotal failed")
	}

	if _, err := ApplySnapshot(db2, tampered); err == nil {
		t.Fatal("ApplySnapshot must fail when coins_total is tampered (not checksum-covered)")
	}
}

// TestSnapshot_IssuanceRateRoundtrip confirms the thermostat issuance rate
// survives a snapshot round-trip and is covered by the checksum (tampering it
// fails verification). The rate is stateful (the loop steps from it), so it must
// persist rather than be re-derived.
func TestSnapshot_IssuanceRateRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	data, err := CreateSnapshot(db, 9, nil, nil, nil, nil, 0, 0, 18, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if got := snapshot.IssuanceRateMicro(); got != 18 {
		t.Errorf("restored issuance_rate_micro: got %d, want 18", got)
	}

	// Tamper the issuance_rate_micro field in place; the checksum must catch it.
	tampered := make([]byte, len(data))
	copy(tampered, data)
	tamperedSnap := types.GetRootAsSnapshot(tampered, 0)
	if !tamperedSnap.MutateIssuanceRateMicro(99999) {
		t.Fatal("MutateIssuanceRateMicro failed")
	}

	if _, err := ApplySnapshot(db2, tampered); err == nil {
		t.Fatal("ApplySnapshot must fail when issuance_rate_micro is tampered (not checksum-covered)")
	}
}

// TestSnapshot_EpochStateRoundtrip confirms the consensus regime state (the opaque
// epoch_state blob) survives a snapshot round-trip and is covered by the checksum, so
// a joiner past the first boundary imports it rather than wedging.
func TestSnapshot_EpochStateRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	regime := []byte{0xDE, 0xAD, 0xBE, 0xEF, 0x01, 0x02, 0x03, 0x04}

	data, err := CreateSnapshot(db, 9, nil, nil, nil, nil, 0, 0, 0, regime)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if got := ExtractRegimeState(snapshot); !bytes.Equal(got, regime) {
		t.Fatalf("restored epoch_state: got %x, want %x", got, regime)
	}

	// Tamper the epoch_state bytes in place; the checksum must catch it.
	tampered := make([]byte, len(data))
	copy(tampered, data)
	tamperedSnap := types.GetRootAsSnapshot(tampered, 0)
	if !tamperedSnap.MutateEpochState(0, 0xFF) {
		t.Fatal("MutateEpochState failed")
	}

	if _, err := ApplySnapshot(db2, tampered); err == nil {
		t.Fatal("ApplySnapshot must fail when epoch_state is tampered (not checksum-covered)")
	}
}

// TestSnapshot_ValidatorStakeRoundtrip confirms that two validators with
// distinct self-stake, delegated total, and jail flag survive an encode/decode
// round-trip with both records intact (a single-validator test would not catch
// a loop-guard misalignment), and that the stake fields are checksum-covered.
func TestSnapshot_ValidatorStakeRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	v1 := &consensus.ValidatorInfo{
		QUICAddr:       "127.0.0.1:9001",
		SelfStake:      111,
		DelegatedTotal: 222,
		Jailed:         false,
	}
	v1.Pubkey[0] = 1
	v2 := &consensus.ValidatorInfo{
		QUICAddr:       "127.0.0.1:9002",
		SelfStake:      333,
		DelegatedTotal: 444,
		Jailed:         true,
	}
	v2.Pubkey[0] = 2

	data, err := CreateSnapshot(db, 100, []*consensus.ValidatorInfo{v1, v2}, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot (checksum must cover stake): %v", err)
	}

	extracted := ExtractValidators(snapshot)
	if len(extracted) != 2 {
		t.Fatalf("extracted validators count = %d, want 2 (loop guard misalignment?)", len(extracted))
	}

	// Sorted by pubkey: v1 (pubkey[0]=1) first, v2 (pubkey[0]=2) second.
	if extracted[0].SelfStake != 111 || extracted[0].DelegatedTotal != 222 || extracted[0].Jailed {
		t.Errorf("v1 stake not preserved: self=%d delegated=%d jailed=%v",
			extracted[0].SelfStake, extracted[0].DelegatedTotal, extracted[0].Jailed)
	}
	if extracted[1].SelfStake != 333 || extracted[1].DelegatedTotal != 444 || !extracted[1].Jailed {
		t.Errorf("v2 stake not preserved: self=%d delegated=%d jailed=%v",
			extracted[1].SelfStake, extracted[1].DelegatedTotal, extracted[1].Jailed)
	}
}

// TestSnapshot_RewardCoinRoundtrip checks the validator RewardCoin designation
// survives an encode/decode round-trip and is covered by the snapshot checksum
// (it rides encodeValidators, which the checksum hashes).
func TestSnapshot_RewardCoinRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	v1 := &consensus.ValidatorInfo{
		QUICAddr:  "127.0.0.1:9001",
		SelfStake: 111,
	}
	v1.Pubkey[0] = 1
	v1.RewardCoin = [32]byte{0xAA, 0xBB, 0xCC}
	v2 := &consensus.ValidatorInfo{
		QUICAddr:  "127.0.0.1:9002",
		SelfStake: 333,
	}
	v2.Pubkey[0] = 2
	// v2 leaves RewardCoin unset (zero) to cover the absent-designation case.

	data, err := CreateSnapshot(db, 100, []*consensus.ValidatorInfo{v1, v2}, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot (checksum must cover reward coin): %v", err)
	}

	extracted := ExtractValidators(snapshot)
	if len(extracted) != 2 {
		t.Fatalf("extracted validators count = %d, want 2", len(extracted))
	}

	if extracted[0].RewardCoin != ([32]byte{0xAA, 0xBB, 0xCC}) {
		t.Errorf("v1 reward coin not preserved: %x", extracted[0].RewardCoin)
	}
	if extracted[1].RewardCoin != ([32]byte{}) {
		t.Errorf("v2 reward coin should be zero (unset): %x", extracted[1].RewardCoin)
	}
}

func TestChecksumVerification_Corrupted(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	id := [32]byte{42}
	obj := buildTestObject(id, 1, []byte("test content"))
	if err := db.Set(state.ObjectKey(id), obj); err != nil {
		t.Fatalf("store obj: %v", err)
	}

	data, err := CreateSnapshot(db, 10, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Corrupt the content of the object, which only the checksum can tell
	corrupted := bytes.Clone(data)
	var carried types.SnapshotObject
	if !types.GetRootAsSnapshot(corrupted, 0).Objects(&carried, 0) {
		t.Fatal("the snapshot carries no object")
	}
	carried.DataBytes()[len(carried.DataBytes())/2] ^= 0xFF

	// Apply should fail with corrupted data
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	_, err = ApplySnapshot(db2, corrupted)
	if err == nil {
		t.Fatalf("ApplySnapshot with corrupted data should fail")
	}
}

func TestFullRoundtrip_CreateCompressDecompressApply(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Create multiple objects
	for i := 0; i < 10; i++ {
		id := [32]byte{byte(i)}
		content := bytes.Repeat([]byte{byte(i)}, 100)
		obj := buildTestObject(id, uint64(i), content)
		if err := db.Set(state.ObjectKey(id), obj); err != nil {
			t.Fatalf("store obj %d: %v", i, err)
		}
	}

	// Create snapshot
	data, err := CreateSnapshot(db, 999, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	// Compress
	compressed, err := CompressSnapshot(data)
	if err != nil {
		t.Fatalf("CompressSnapshot: %v", err)
	}

	// Decompress
	decompressed, err := DecompressSnapshot(compressed)
	if err != nil {
		t.Fatalf("DecompressSnapshot: %v", err)
	}

	// Apply
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	snapshot, err := ApplySnapshot(db2, decompressed)
	if err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if snapshot.LastCommittedRound() != 999 {
		t.Errorf("lastCommittedRound = %d, want 999", snapshot.LastCommittedRound())
	}

	if snapshot.ObjectsLength() != 10 {
		t.Errorf("objects length = %d, want 10", snapshot.ObjectsLength())
	}

	// Verify all objects
	for i := 0; i < 10; i++ {
		id := [32]byte{byte(i)}
		retrieved, err := db2.Get(state.ObjectKey(id))
		if err != nil {
			t.Fatalf("get obj %d: %v", i, err)
		}
		if retrieved == nil {
			t.Errorf("obj %d not found", i)
		}
	}
}

func TestDeterministicChecksum(t *testing.T) {
	// Create same objects in different order, checksum should be identical
	db1, cleanup1 := createTestStorage(t)
	defer cleanup1()

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	id1 := [32]byte{1}
	id2 := [32]byte{2}
	obj1 := buildTestObject(id1, 1, []byte("content1"))
	obj2 := buildTestObject(id2, 2, []byte("content2"))

	// Store in order 1, 2
	db1.Set(id1[:], obj1)
	db1.Set(id2[:], obj2)

	// Store in order 2, 1
	db2.Set(id2[:], obj2)
	db2.Set(id1[:], obj1)

	data1, _ := CreateSnapshot(db1, 42, nil, nil, nil, nil, 0, 0, 0, nil)
	data2, _ := CreateSnapshot(db2, 42, nil, nil, nil, nil, 0, 0, 0, nil)

	snap1 := types.GetRootAsSnapshot(data1, 0)
	snap2 := types.GetRootAsSnapshot(data2, 0)

	checksum1 := snap1.ChecksumBytes()
	checksum2 := snap2.ChecksumBytes()

	if !bytes.Equal(checksum1, checksum2) {
		t.Errorf("checksums should be identical regardless of insertion order")
	}
}

func TestCreateSnapshot_WithValidators(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Create validators
	v1 := &consensus.ValidatorInfo{QUICAddr: "127.0.0.1:9001"}
	v1.Pubkey[0] = 1
	v2 := &consensus.ValidatorInfo{QUICAddr: "127.0.0.1:9002"}
	v2.Pubkey[0] = 2
	validators := []*consensus.ValidatorInfo{v1, v2}

	data, err := CreateSnapshot(db, 100, validators, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	// Extract and verify validators
	extracted := ExtractValidators(snapshot)
	if len(extracted) != 2 {
		t.Fatalf("extracted validators count = %d, want 2", len(extracted))
	}

	// Validators should be sorted (pubkey[0]=1 < pubkey[0]=2)
	if extracted[0].Pubkey[0] != 1 {
		t.Errorf("first validator pubkey[0] = %d, want 1", extracted[0].Pubkey[0])
	}
	if extracted[1].Pubkey[0] != 2 {
		t.Errorf("second validator pubkey[0] = %d, want 2", extracted[1].Pubkey[0])
	}
}

func TestSnapshotReplicationAffectsChecksum(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Same objects, different replication in tracker entries
	trackerA := []consensus.ObjectTrackerEntry{
		{ID: consensus.Hash{1}, Version: 1, Replication: 3},
	}
	trackerB := []consensus.ObjectTrackerEntry{
		{ID: consensus.Hash{1}, Version: 1, Replication: 5},
	}

	dataA, err := CreateSnapshot(db, 0, nil, nil, trackerA, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot A: %v", err)
	}

	dataB, err := CreateSnapshot(db, 0, nil, nil, trackerB, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot B: %v", err)
	}

	snapA := types.GetRootAsSnapshot(dataA, 0)
	snapB := types.GetRootAsSnapshot(dataB, 0)

	if bytes.Equal(snapA.ChecksumBytes(), snapB.ChecksumBytes()) {
		t.Error("different replication values should produce different checksums")
	}
}

func TestSnapshotReplicationPreserved(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	id := [32]byte{1}
	obj := buildTestObjectWithReplication(id, 1, []byte("content"), 5)
	if err := db.Set(state.ObjectKey(id), obj); err != nil {
		t.Fatalf("store obj: %v", err)
	}

	tracker := []consensus.ObjectTrackerEntry{
		{ID: consensus.Hash{1}, Version: 1, Replication: 5},
	}

	data, err := CreateSnapshot(db, 10, nil, nil, tracker, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	// Extract tracker entries and verify replication preserved
	entries, err := ExtractTrackerEntries(snapshot)
	if err != nil {
		t.Fatalf("ExtractTrackerEntries: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("expected 1 tracker entry, got %d", len(entries))
	}

	if entries[0].Replication != 5 {
		t.Errorf("expected replication=5, got %d", entries[0].Replication)
	}

	if entries[0].Version != 1 {
		t.Errorf("expected version=1, got %d", entries[0].Version)
	}

	// Verify checksum is still valid (ApplySnapshot checks it)
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	_, err = ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot should succeed with valid checksum: %v", err)
	}
}

// TestSnapshot_ParentAndChildCountRoundtrip confirms a tracker entry's parent
// kind, parent reference, and child count survive a CreateSnapshot ->
// ExtractTrackerEntries round-trip unchanged. Without this, a joined node's
// tracker would diverge from the founder's the moment any object declares a
// parent, since the joiner's Import writes whatever the snapshot shipped.
func TestSnapshot_ParentAndChildCountRoundtrip(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	parentID := consensus.Hash{0xAA}
	childID := consensus.Hash{0xBB}

	tracker := []consensus.ObjectTrackerEntry{
		{ID: parentID, Version: 1, ParentKind: 0, Parent: consensus.Hash{}, ChildCount: 2},
		{ID: childID, Version: 1, ParentKind: 1, Parent: parentID, ChildCount: 0},
	}

	data, err := CreateSnapshot(db, 10, nil, nil, tracker, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)
	entries, err := ExtractTrackerEntries(snapshot)
	if err != nil {
		t.Fatalf("ExtractTrackerEntries: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("extracted %d tracker entries, want 2", len(entries))
	}

	byID := make(map[consensus.Hash]consensus.ObjectTrackerEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}

	parent := byID[parentID]
	if parent.ParentKind != 0 || parent.ChildCount != 2 {
		t.Errorf("parent entry = %+v, want ParentKind=0 ChildCount=2", parent)
	}

	child := byID[childID]
	if child.ParentKind != 1 || child.Parent != parentID || child.ChildCount != 0 {
		t.Errorf("child entry = %+v, want ParentKind=1 Parent=%x ChildCount=0", child, parentID)
	}

	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()
	if _, err := ApplySnapshot(db2, data); err != nil {
		t.Fatalf("ApplySnapshot should succeed with valid checksum: %v", err)
	}
}

// TestSnapshot_ParentFieldsAffectChecksum confirms the checksum covers the
// tracker entry's parent kind, parent reference, and child count: a snapshot
// that differs only in one of these fields must produce a different checksum,
// otherwise a tampered or divergent parent edge would pass verification.
func TestSnapshot_ParentFieldsAffectChecksum(t *testing.T) {
	base := consensus.ObjectTrackerEntry{ID: consensus.Hash{1}, Version: 1, ParentKind: 0, Parent: consensus.Hash{0xAA}, ChildCount: 3}

	cases := []struct {
		name    string
		variant consensus.ObjectTrackerEntry
	}{
		{"parent_kind", func() consensus.ObjectTrackerEntry { e := base; e.ParentKind = 1; return e }()},
		{"parent", func() consensus.ObjectTrackerEntry { e := base; e.Parent = consensus.Hash{0xBB}; return e }()},
		{"child_count", func() consensus.ObjectTrackerEntry { e := base; e.ChildCount = 4; return e }()},
	}

	db, cleanup := createTestStorage(t)
	defer cleanup()

	baseData, err := CreateSnapshot(db, 0, nil, nil, []consensus.ObjectTrackerEntry{base}, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot base: %v", err)
	}
	baseSnap := types.GetRootAsSnapshot(baseData, 0)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			variantData, err := CreateSnapshot(db, 0, nil, nil, []consensus.ObjectTrackerEntry{tc.variant}, nil, 0, 0, 0, nil)
			if err != nil {
				t.Fatalf("CreateSnapshot variant: %v", err)
			}
			variantSnap := types.GetRootAsSnapshot(variantData, 0)

			if bytes.Equal(baseSnap.ChecksumBytes(), variantSnap.ChecksumBytes()) {
				t.Errorf("%s: checksum unchanged despite differing tracker entry", tc.name)
			}
		})
	}
}

func TestSnapshot_WithDomains(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	domains := []state.DomainEntry{
		{Name: "alpha.pod", ObjectID: [32]byte{0xAA}},
		{Name: "beta.pod", ObjectID: [32]byte{0xBB}},
	}

	data, err := CreateSnapshot(db, 50, nil, nil, nil, domains, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	if snapshot.DomainsLength() != 2 {
		t.Fatalf("domains length = %d, want 2", snapshot.DomainsLength())
	}

	// Extract and verify roundtrip
	extracted := ExtractDomains(snapshot)
	if len(extracted) != 2 {
		t.Fatalf("extracted domains count = %d, want 2", len(extracted))
	}

	// Verify checksum is valid (ApplySnapshot checks it)
	db2, cleanup2 := createTestStorage(t)
	defer cleanup2()

	_, err = ApplySnapshot(db2, data)
	if err != nil {
		t.Fatalf("ApplySnapshot should succeed with valid checksum: %v", err)
	}
}

func TestSnapshot_DomainsAffectChecksum(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	domainsA := []state.DomainEntry{
		{Name: "alpha.pod", ObjectID: [32]byte{0xAA}},
	}
	domainsB := []state.DomainEntry{
		{Name: "beta.pod", ObjectID: [32]byte{0xBB}},
	}

	dataA, err := CreateSnapshot(db, 0, nil, nil, nil, domainsA, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot A: %v", err)
	}

	dataB, err := CreateSnapshot(db, 0, nil, nil, nil, domainsB, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot B: %v", err)
	}

	snapA := types.GetRootAsSnapshot(dataA, 0)
	snapB := types.GetRootAsSnapshot(dataB, 0)

	if bytes.Equal(snapA.ChecksumBytes(), snapB.ChecksumBytes()) {
		t.Error("different domains should produce different checksums")
	}
}

// TestSnapshot_DomainRoundTrip_OwnerExpiry asserts a domain leaf's owner and
// expiry epoch — not just its name and object — survive a snapshot round
// trip byte-for-byte.
func TestSnapshot_DomainRoundTrip_OwnerExpiry(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	domains := []state.DomainEntry{
		{Name: "alpha.pod", ObjectID: [32]byte{0xAA}, Owner: [32]byte{0x11}, ExpiryEpoch: 42},
	}

	data, err := CreateSnapshot(db, 50, nil, nil, nil, domains, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)
	extracted := ExtractDomains(snapshot)
	if len(extracted) != 1 {
		t.Fatalf("extracted domains count = %d, want 1", len(extracted))
	}

	got := extracted[0]
	if got.Owner != domains[0].Owner {
		t.Errorf("owner = %x, want %x", got.Owner, domains[0].Owner)
	}
	if got.ExpiryEpoch != domains[0].ExpiryEpoch {
		t.Errorf("expiry_epoch = %d, want %d", got.ExpiryEpoch, domains[0].ExpiryEpoch)
	}
}

// TestSnapshot_DomainOwnerAffectsChecksum asserts two domain sets identical
// in name, object, and expiry but differing in owner produce different
// checksums: the owner is part of what the snapshot commits to, not a
// long-along field the checksum ignores.
func TestSnapshot_DomainOwnerAffectsChecksum(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	domainsA := []state.DomainEntry{
		{Name: "alpha.pod", ObjectID: [32]byte{0xAA}, Owner: [32]byte{0x11}, ExpiryEpoch: 5},
	}
	domainsB := []state.DomainEntry{
		{Name: "alpha.pod", ObjectID: [32]byte{0xAA}, Owner: [32]byte{0x22}, ExpiryEpoch: 5},
	}

	dataA, err := CreateSnapshot(db, 0, nil, nil, nil, domainsA, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot A: %v", err)
	}

	dataB, err := CreateSnapshot(db, 0, nil, nil, nil, domainsB, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot B: %v", err)
	}

	snapA := types.GetRootAsSnapshot(dataA, 0)
	snapB := types.GetRootAsSnapshot(dataB, 0)

	if bytes.Equal(snapA.ChecksumBytes(), snapB.ChecksumBytes()) {
		t.Error("a one-bit owner difference must change the snapshot checksum")
	}
}

func TestSnapshot_DomainKeysExcludedFromObjects(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	// Store a real object
	id := [32]byte{42}
	obj := buildTestObject(id, 1, []byte("content"))
	if err := db.Set(state.ObjectKey(id), obj); err != nil {
		t.Fatalf("store obj: %v", err)
	}

	// Store a domain entry directly (simulating what domainStore.set does)
	domainKey := []byte("d:test.pod")
	if err := db.Set(domainKey, make([]byte, 32)); err != nil {
		t.Fatalf("store domain: %v", err)
	}

	data, err := CreateSnapshot(db, 0, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	snapshot := types.GetRootAsSnapshot(data, 0)

	// Should only have the 1 object, domain key should be excluded
	if snapshot.ObjectsLength() != 1 {
		t.Errorf("objects length = %d, want 1 (domain keys should be excluded)", snapshot.ObjectsLength())
	}
}

func TestSnapshot_ValidatorsAffectChecksum(t *testing.T) {
	db, cleanup := createTestStorage(t)
	defer cleanup()

	v1 := &consensus.ValidatorInfo{}
	v1.Pubkey[0] = 1
	v2 := &consensus.ValidatorInfo{}
	v2.Pubkey[0] = 2

	data1, _ := CreateSnapshot(db, 0, []*consensus.ValidatorInfo{v1}, nil, nil, nil, 0, 0, 0, nil)
	data2, _ := CreateSnapshot(db, 0, []*consensus.ValidatorInfo{v2}, nil, nil, nil, 0, 0, 0, nil)

	snap1 := types.GetRootAsSnapshot(data1, 0)
	snap2 := types.GetRootAsSnapshot(data2, 0)

	if bytes.Equal(snap1.ChecksumBytes(), snap2.ChecksumBytes()) {
		t.Error("different validators should produce different checksums")
	}
}

// TestApplySnapshot_RefusesMalformedIDs pins that an entry whose ID is not one
// refuses the whole snapshot, so nothing of a corrupt or hostile snapshot lands,
// and that the key it names is out of reach either way.
func TestApplySnapshot_RefusesMalformedIDs(t *testing.T) {
	malformed := [][]byte{
		[]byte("m:stateAdopted"),
		[]byte("m:commitCursor"),
		bytes.Repeat([]byte{0x01}, 31),
		bytes.Repeat([]byte{0x01}, 33),
		nil,
	}

	for _, id := range malformed {
		db, cleanup := createTestStorage(t)

		valid := objectEntry{id: bytes.Repeat([]byte{0x02}, 32), data: []byte{0x01}}
		data := buildSnapshot(9, []objectEntry{valid, {id: id, data: []byte{0x01}}}, nil, nil, nil, nil, 0, 0, 0, nil, nil)

		if _, err := ApplySnapshot(db, data); err == nil {
			t.Errorf("ApplySnapshot accepted an object with ID %q", id)
		}
		if keys := storedKeys(t, db); len(keys) != 0 {
			t.Errorf("a refused snapshot wrote %q", keys)
		}

		cleanup()
	}
}

// TestSnapshot_CommittedTxsRoundtrip hands a new node the transactions already
// processed: it must remember exactly those, whatever their hashes look like, each with
// the status its source gives it.
func TestSnapshot_CommittedTxsRoundtrip(t *testing.T) {
	source, cleanupSource := createTestStorage(t)
	defer cleanupSource()

	var entries []byte
	for i, hash := range lookalikeIDs() {
		entries = append(binary.BigEndian.AppendUint64(entries, uint64(i)), hash[:]...)
		entries = append(entries, byte(i%4+1))
	}

	records, err := consensus.CommittedTxRecords(entries)
	if err != nil {
		t.Fatalf("build records: %v", err)
	}
	if err := source.SetBatch(records); err != nil {
		t.Fatalf("record transactions: %v", err)
	}

	data, err := CreateSnapshot(source, 5, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("CreateSnapshot: %v", err)
	}

	target, cleanupTarget := createTestStorage(t)
	defer cleanupTarget()
	if _, err := ApplySnapshot(target, data); err != nil {
		t.Fatalf("ApplySnapshot: %v", err)
	}

	if got, want := storedPairs(t, target), storedPairs(t, source); !slices.Equal(got, want) {
		t.Errorf("the new node remembers %q, want %q", got, want)
	}
}

// TestSnapshot_CommittedTxsAreCovered alters the list of processed transactions in a
// finished snapshot, and builds one that is not made of whole entries and one with a
// byte that is no status. All must be refused with nothing written.
func TestSnapshot_CommittedTxsAreCovered(t *testing.T) {
	entry := append(bytes.Repeat([]byte{0xAB}, 40), 2)
	entries := append(bytes.Clone(entry), entry...)

	altered := buildSnapshot(9, nil, nil, nil, nil, nil, 0, 0, 0, nil, entries)
	types.GetRootAsSnapshot(altered, 0).CommittedTxsBytes()[40] ^= 1

	for name, data := range map[string][]byte{
		"altered":     altered,
		"cut in half": buildSnapshot(9, nil, nil, nil, nil, nil, 0, 0, 0, nil, entries[:48]),
		"no status":   buildSnapshot(9, nil, nil, nil, nil, nil, 0, 0, 0, nil, append(bytes.Repeat([]byte{0xAB}, 40), 5)),
	} {
		db, cleanup := createTestStorage(t)

		if _, err := ApplySnapshot(db, data); err == nil {
			t.Errorf("%s: snapshot accepted", name)
		}
		if keys := storedKeys(t, db); len(keys) != 0 {
			t.Errorf("%s: a refused snapshot wrote %q", name, keys)
		}

		cleanup()
	}
}

// storedPairs lists every key in db, each followed by its value.
func storedPairs(t *testing.T, db *storage.Storage) []string {
	t.Helper()

	var pairs []string
	err := db.IteratePrefix(nil, func(key, value []byte) error {
		pairs = append(pairs, string(key)+"="+string(value))
		return nil
	})
	if err != nil {
		t.Fatalf("list pairs: %v", err)
	}

	return pairs
}

// storedKeys lists every key in db.
func storedKeys(t *testing.T, db *storage.Storage) []string {
	t.Helper()

	var keys []string
	err := db.IteratePrefix(nil, func(key, _ []byte) error {
		keys = append(keys, string(key))
		return nil
	})
	if err != nil {
		t.Fatalf("list keys: %v", err)
	}

	return keys
}
