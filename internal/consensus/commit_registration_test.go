package consensus

import (
	"testing"

	"BluePods/internal/types"
)

// TestHandleRegisterValidator_EpochAdditionsUniform checks that a registration is an
// addition of the epoch on every node alike, even one whose live set already held the
// validator. The fingerprint covers the additions, so one node missing it would fork.
func TestHandleRegisterValidator_EpochAdditionsUniform(t *testing.T) {
	founder := newTestValidator()
	newVal := newTestValidator()

	dagSelf := New(newTestStorage(t), stakedSet([]Hash{founder.pubKey}), nil, testSystemPod, 0, founder.privKey, nil,
		WithEpochLength(100))
	defer dagSelf.Close()

	dagOther := New(newTestStorage(t), stakedSet([]Hash{founder.pubKey}), nil, testSystemPod, 0, founder.privKey, nil,
		WithEpochLength(100))
	defer dagOther.Close()

	// dagSelf ONLY holds the validator before its registration commits.
	dagSelf.validators.Add(newVal.pubKey, "quic://new:9090", [48]byte{0xAA})

	// The identical committed register_validator transaction reaches every
	// node, dagSelf included, through the normal commit path.
	atxBytes := buildValidRegisterATX(t, newVal.pubKey, testSystemPod, "quic://new:9090")
	tx := types.GetRootAsAttestedTransaction(atxBytes, 0).Transaction(nil)

	dagSelf.handleRegisterValidator(tx)
	dagOther.handleRegisterValidator(tx)

	t.Logf("dagSelf  epochAdditions: %x", dagSelf.epochAdditions)
	t.Logf("dagOther epochAdditions: %x", dagOther.epochAdditions)

	if len(dagSelf.epochAdditions) != len(dagOther.epochAdditions) {
		t.Fatalf("epochAdditions asymmetric: dagSelf has %d entries, dagOther has %d (diff = the self-registering node's own key)",
			len(dagSelf.epochAdditions), len(dagOther.epochAdditions))
	}

	assertEpochAdditionsHasOnce(t, dagSelf.epochAdditions, newVal.pubKey, "dagSelf")
	assertEpochAdditionsHasOnce(t, dagOther.epochAdditions, newVal.pubKey, "dagOther")
}

// assertEpochAdditionsHasOnce fails the test unless pubkey appears in
// additions exactly once, reporting label to identify which DAG failed.
func assertEpochAdditionsHasOnce(t *testing.T, additions []Hash, pubkey Hash, label string) {
	t.Helper()

	count := 0
	for _, a := range additions {
		if a == pubkey {
			count++
		}
	}

	if count != 1 {
		t.Errorf("%s: expected joining key exactly once in epochAdditions, found %d times", label, count)
	}
}
