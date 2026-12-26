package consensus

import (
	"crypto/ed25519"
	"errors"
	"strings"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// =============================================================================
// Vertex Validation Tests
// =============================================================================

// TestValidateSignature_InvalidSig verifies corrupt signature is rejected.
func TestValidateSignature_InvalidSig(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()

	// Build a valid vertex, then corrupt the signature
	data := buildTestVertex(t, validators[1], 0, nil, 1)
	vertex := types.GetRootAsVertex(data, 0)

	// Corrupt one byte of the signature in the buffer
	sigBytes := vertex.SignatureBytes()
	if len(sigBytes) > 0 {
		sigBytes[0] ^= 0xFF
	}

	err := dag.validateSignature(vertex)
	if err == nil {
		t.Fatal("expected error for invalid signature")
	}

	if !strings.Contains(err.Error(), "invalid signature") {
		t.Errorf("expected 'invalid signature', got: %v", err)
	}
}

// TestValidateEpoch_Mismatch verifies an epoch the vertex's own ANCHORED
// FRONTIER cannot have reached is rejected.
func TestValidateEpoch_Mismatch(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithEpochLength(10))
	defer dag.Close()

	// A producer anchoring frontier 0 has committed nothing past the genesis
	// epoch, so its commit clock cannot read epoch 2.
	data := buildTestVertexAnchored(t, validators[1], 0, nil, 2, 0)
	vertex := types.GetRootAsVertex(data, 0)

	err := dag.validateEpoch(vertex)
	if err == nil {
		t.Fatal("expected error for epoch mismatch")
	}

	if !strings.Contains(err.Error(), "epoch mismatch") {
		t.Errorf("expected 'epoch mismatch', got: %v", err)
	}
}

// TestValidateEpoch_Window pins the two-sided, receiver-independent window a
// header's epoch must fall in: the epoch the vertex's ANCHORED FRONTIER commits
// in, or that value plus or minus one. Both fields are stamped off the producer's
// commit state, so the window is honest under any commit lag — while the vertex's
// ROUND comes from the production clock and says nothing about the epoch its
// producer had reached.
//
// The first three cases are the three witnesses from the batch-3 scenario
// battery, each one an honest node whose entire production a round-derived window
// rejected network-wide. The rest are the liar bounds: two epochs off the
// frontier-derived value, on both sides.
//
// The receiver's own currentEpoch is left at 0 throughout: every case is decided
// from the vertex's own header alone.
func TestValidateEpoch_Window(t *testing.T) {
	tests := []struct {
		name        string // name describes the shape being pinned
		epochLength uint64 // epochLength is the receiver's configured epoch length
		round       uint64 // round is the round the vertex claims
		frontier    uint64 // frontier is the committed round the vertex anchors
		epoch       uint64 // epoch is the epoch the vertex's header claims
		wantReject  bool   // wantReject is true when the claim must be rejected
	}{
		{
			// TestScenarioPartition/across_epoch_boundary: the isolated node
			// kept producing rounds it could not commit, healed with its cursor
			// at 153 (epoch 1) while producing at round 546, and every peer
			// rejected the lot as wrong_epoch.
			name:        "partition heal: commit cursor 388 rounds below production",
			epochLength: 150,
			round:       546,
			frontier:    152,
			epoch:       1,
		},
		{
			// A cold-restarted holder resumes production at
			// lastProducedRound+1, which sits far BELOW the cursor it restored.
			name:        "cold restart: production resumed 600 rounds below the cursor",
			epochLength: 100,
			round:       640,
			frontier:    1250,
			epoch:       12,
		},
		{
			// TestScenarioStress runs epochLength 50, so sustained load puts
			// the commit lag over two epoch lengths without any fault at all.
			name:        "sustained load: commit lag above two epoch lengths",
			epochLength: 50,
			round:       460,
			frontier:    310,
			epoch:       6,
		},
		{
			// The boundary round R = k*epochLength transitions to epoch k
			// BEFORE it is recorded as the frontier, and commitEpochForRound
			// maps it to k-1: the +1 edge is reached on every boundary.
			name:        "boundary round: transitioned but frontier still maps below",
			epochLength: 150,
			round:       151,
			frontier:    150,
			epoch:       1,
		},
		{
			name:        "the frontier's own epoch",
			epochLength: 50,
			frontier:    310,
			round:       460,
			epoch:       7,
		},
		{
			name:        "one epoch below the frontier",
			epochLength: 50,
			round:       460,
			frontier:    310,
			epoch:       5,
		},
		{
			name:        "two epochs above the frontier is forged",
			epochLength: 50,
			round:       460,
			frontier:    310,
			epoch:       8,
			wantReject:  true,
		},
		{
			name:        "two epochs below the frontier is a stale validator set",
			epochLength: 50,
			round:       460,
			frontier:    310,
			epoch:       4,
			wantReject:  true,
		},
		{
			// An indexer-less producer anchors frontier 0 forever: its window
			// stays [0,1] however far its live epoch runs. See validateEpoch.
			name:        "frontier 0 past the genesis window is rejected",
			epochLength: 150,
			round:       546,
			frontier:    0,
			epoch:       2,
			wantReject:  true,
		},
		{
			name:        "epochs disabled: epoch 0 is the only claim",
			epochLength: 0,
			round:       5500,
			frontier:    5400,
			epoch:       0,
		},
		{
			name:        "epochs disabled: a nonzero epoch is rejected",
			epochLength: 0,
			round:       5500,
			frontier:    5400,
			epoch:       1,
			wantReject:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := newTestStorage(t)
			validators, vs := newTestValidatorSet(4)

			dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithEpochLength(tt.epochLength))
			defer dag.Close()

			data := buildTestVertexAnchored(t, validators[1], tt.round, nil, tt.epoch, tt.frontier)
			err := dag.validateEpoch(types.GetRootAsVertex(data, 0))

			if tt.wantReject && !errors.Is(err, errWrongEpoch) {
				t.Fatalf("epoch %d at frontier %d must be rejected, got: %v", tt.epoch, tt.frontier, err)
			}

			if !tt.wantReject && err != nil {
				t.Fatalf("epoch %d at frontier %d must validate: %v", tt.epoch, tt.frontier, err)
			}
		})
	}
}

// TestValidateParents_Missing verifies parent not in store is rejected.
func TestValidateParents_Missing(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()

	// Build vertex referencing a parent hash that doesn't exist in the store
	fakeParent := Hash{0xDE, 0xAD}
	data := buildTestVertexWithParentLinks(t, validators[1], 1, 1,
		[]parentLink{{hash: fakeParent, producer: validators[0].pubKey}},
	)
	vertex := types.GetRootAsVertex(data, 0)

	err := dag.validateParents(vertex)
	if err == nil {
		t.Fatal("expected error for missing parent")
	}

	if !strings.Contains(err.Error(), "parent not found") {
		t.Errorf("expected 'parent not found', got: %v", err)
	}
}

// TestValidateParents_WrongRound verifies parent from wrong round is rejected.
func TestValidateParents_WrongRound(t *testing.T) {
	db := newTestStorage(t)
	validators, vs := newTestValidatorSet(4)

	dag := New(db, vs, nil, testSystemPod, 1, validators[0].privKey, nil)
	defer dag.Close()

	// Store a round-0 vertex
	r0data := buildTestVertex(t, validators[0], 0, nil, 1)
	r0vertex := types.GetRootAsVertex(r0data, 0)
	var r0hash Hash
	copy(r0hash[:], r0vertex.HashBytes())
	dag.store.add(r0data, r0hash, 0, validators[0].pubKey)

	// Build a round-2 vertex referencing the round-0 parent
	// validateParents expects parents from round N-1 = 1, but our parent is round 0
	data := buildTestVertexWithParentLinks(t, validators[1], 2, 1,
		[]parentLink{{hash: r0hash, producer: validators[0].pubKey}},
	)
	vertex := types.GetRootAsVertex(data, 0)

	err := dag.validateParents(vertex)
	if err == nil {
		t.Fatal("expected error for parent round mismatch")
	}

	if !strings.Contains(err.Error(), "parent round mismatch") {
		t.Errorf("expected 'parent round mismatch', got: %v", err)
	}
}

// parentLink represents a parent reference with a hash and producer.
type parentLink struct {
	hash     Hash // hash is the parent vertex hash
	producer Hash // producer is the parent vertex producer
}

// buildTestVertexWithParentLinks creates a signed vertex with specific parent links.
func buildTestVertexWithParentLinks(t *testing.T, v testValidator, round uint64, epoch uint64, parents []parentLink) []byte {
	t.Helper()

	builder := flatbuffers.NewBuilder(2048)

	// Build parent links
	parentOffsets := make([]flatbuffers.UOffsetT, len(parents))
	for i, p := range parents {
		hVec := builder.CreateByteVector(p.hash[:])
		pVec := builder.CreateByteVector(p.producer[:])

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

	types.VertexStartTransactionsVector(builder, 0)
	txsVec := builder.EndVector(0)

	producerVec := builder.CreateByteVector(v.pubKey[:])

	// Build unsigned vertex first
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

	parentOffsets = make([]flatbuffers.UOffsetT, len(parents))
	for i, p := range parents {
		hVec := builder.CreateByteVector(p.hash[:])
		pVec := builder.CreateByteVector(p.producer[:])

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

	types.VertexStartTransactionsVector(builder, 0)
	txsVec = builder.EndVector(0)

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
