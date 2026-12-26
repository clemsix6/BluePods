//go:build !js

package client

import (
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/types"
)

// What this package restates of the consensus rules is compared here with internal/consensus,
// whose database does not compile for a browser.

// TestDelegationPositionIDMatchesConsensus verifies the client's local
// delegationPositionID reproduces internal/consensus.DelegationID exactly, so
// a Delegate's returned position ID always matches what commit.go derives
// Go-side. The two must never drift.
func TestDelegationPositionIDMatchesConsensus(t *testing.T) {
	var delegator, validator [32]byte
	for i := range delegator {
		delegator[i] = byte(i + 1)
		validator[i] = byte(255 - i)
	}

	got := delegationPositionID(delegator, validator)
	want := consensus.DelegationID(delegator, validator)

	if got != want {
		t.Errorf("delegationPositionID mismatch: got %x, want %x", got[:8], want[:8])
	}
}

// TestClientBudgetIsAccepted checks what the client declares against the bounds the
// network enforces, for a paid call and for a validator's free departure: a budget out
// of bounds is refused at commit whoever pays.
func TestClientBudgetIsAccepted(t *testing.T) {
	w := newGasTestWallet([32]byte{0x11})
	params := consensus.DefaultFeeParams()

	paid, _ := mustBuild(t)(w.buildCoinTx(testTerms, [32]byte{1}, "split", nil, []uint16{0}, [32]byte{0x11}, 3))
	departure, _ := mustBuild(t)(buildSignedTx(w.signer, testTerms, [32]byte{1}, "deregister_validator", nil, nil, nil, nil, nil, nil))

	for name, txBytes := range map[string][]byte{"split": paid, "departure": departure} {
		if budget := types.GetRootAsTransaction(txBytes, 0).MaxGas(); budget < params.MinGas || budget > params.MaxGas {
			t.Errorf("%s declares max_gas %d, the network accepts %d to %d", name, budget, params.MinGas, params.MaxGas)
		}
	}
}
