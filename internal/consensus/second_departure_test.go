package consensus

import (
	"testing"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// TestDeparture_CanBeAskedAgainAfterAReturn checks a validator that left can come back as
// it was, same address and same reward coin, and leave again: asking twice for the same
// thing is two transactions, never a duplicate. A registration refused during the
// departure stays without effect, even sent again once the validator is forgotten.
func TestDeparture_CanBeAskedAgainAfterAReturn(t *testing.T) {
	r := newCommitRig(t, true)
	r.dag.epochLength = 10

	validators, _ := newTestValidatorSet(1)
	v := validators[0]

	for _, stay := range []string{"first", "second"} {
		if verdict := r.commit(t, r.registration(t, v)); !verdict.Success || !r.dag.validators.Contains(v.pubKey) {
			t.Fatalf("%s registration: verdict %+v, member %v", stay, verdict, r.dag.validators.Contains(v.pubKey))
		}

		leave := genesis.BuildDeregisterValidatorRawTx(v.privKey, r.pod, genesis.NewTerms(r.dag.Epoch()))
		if verdict := r.commit(t, genesis.WrapInATX(leave)); !verdict.Success {
			t.Fatalf("%s departure: verdict %+v", stay, verdict)
		}

		early := r.registration(t, v)
		if verdict := r.commit(t, early); verdict.Success {
			t.Fatalf("%s departure: a registration before its end succeeded", stay)
		}

		r.crossUntilForgotten(t, v.pubKey)

		r.dag.commitMu.Lock()
		r.dag.executeTx(types.GetRootAsAttestedTransaction(early, 0), 1, Hash{}, nil, Hash{})
		r.dag.commitMu.Unlock()
		if r.dag.validators.Contains(v.pubKey) {
			t.Fatalf("%s departure: the refused registration took effect when sent again", stay)
		}
	}
}

// registration signs a registration of v, always with the same address and no reward coin.
func (r *commitRig) registration(t *testing.T, v testValidator) []byte {
	t.Helper()

	key, err := attest.DeriveFromED25519(v.privKey)
	if err != nil {
		t.Fatalf("derive BLS key: %v", err)
	}

	return genesis.WrapInATX(genesis.BuildRegisterValidatorRawTx(v.privKey, r.pod, "127.0.0.1:9000",
		key.PublicKeyBytes(), key.ProveKeyPossession(v.pubKey), [32]byte{}, genesis.NewTerms(r.dag.Epoch())))
}

// crossUntilForgotten crosses epoch boundaries until validator is out of the set, and
// fails if a departure takes more of them than the protocol gives it.
func (r *commitRig) crossUntilForgotten(t *testing.T, validator Hash) {
	t.Helper()

	r.dag.commitMu.Lock()
	defer r.dag.commitMu.Unlock()

	for range 2 {
		r.dag.transitionEpoch((r.dag.currentEpoch + 1) * r.dag.epochLength)
		if !r.dag.validators.Contains(validator) {
			return
		}
	}

	t.Fatal("the validator is still in the set after its departure")
}
