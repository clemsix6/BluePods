package aggregation

import (
	"testing"

	"BluePods/internal/attest"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/sync"
	"BluePods/internal/types"
)

// TestJoinerAttestsWithItsOwnKey builds a node from the snapshot of another, as a join
// does, and asks it to attest an object it now holds. A client counts an attestation
// under the key of the node that gave it, so one made by the source of the snapshot
// would be worth nothing.
func TestJoinerAttestsWithItsOwnKey(t *testing.T) {
	source, joined := newSigTestStorage(t), newSigTestStorage(t)
	sourceKey, joinerKey := newTestBLSKey(t), newTestBLSKey(t)

	id, version := [32]byte{0x11, 0x22}, uint64(3)
	data := createTestObject(t, id, version, 5, []byte("content"))
	if err := source.Set(state.ObjectKey(id), data); err != nil {
		t.Fatalf("store object: %v", err)
	}

	hash := attest.ComputeObjectHash(types.GetRootAsObject(data, 0))
	if err := PutObjectSig(source, id, version, sourceKey.Sign(hash[:])); err != nil {
		t.Fatalf("store the signature of the source: %v", err)
	}

	snapshot, err := sync.CreateSnapshot(source, 7, nil, nil, nil, nil, 0, 0, 0, nil)
	if err != nil {
		t.Fatalf("create snapshot: %v", err)
	}
	if _, err := sync.ApplySnapshot(joined, snapshot); err != nil {
		t.Fatalf("apply snapshot: %v", err)
	}

	holds := func([32]byte, uint16) bool { return true }
	joiner := NewHandler(state.New(joined, &podvm.Pool{}), joinerKey, joined, holds)

	// The first answer is signed on demand, the second comes from what was stored.
	for _, answer := range []string{"signed", "stored"} {
		raw, err := joiner.processRequest(&AttestationRequest{ObjectID: id, Version: version})
		if err != nil {
			t.Fatalf("%s answer: %v", answer, err)
		}

		resp, err := attest.DecodePositiveResponse(raw)
		if err != nil {
			t.Fatalf("%s answer: %v", answer, err)
		}

		if resp.Hash != hash || !attest.Verify(resp.Signature, hash[:], joinerKey.PublicKeyBytes()) {
			t.Errorf("the %s answer does not verify under the key of the joiner", answer)
		}
	}
}

// newTestBLSKey draws a BLS key.
func newTestBLSKey(t *testing.T) *BLSKeyPair {
	t.Helper()

	key, err := attest.GenerateBLSKey()
	if err != nil {
		t.Fatalf("generate BLS key: %v", err)
	}

	return key
}
