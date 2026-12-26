package consensus

import (
	"strings"
	"testing"

	"BluePods/internal/genesis"
)

// TestGasBudget_StopsThePod runs the same call under a budget it exceeds and under
// one that covers it. The declared budget is what the sender pays for, so it must be
// what the pod gets: running out fails the call like any other, creates nothing and
// keeps the fee, deposit included.
func TestGasBudget_StopsThePod(t *testing.T) {
	const funded = 500_000

	key, owner := newAccount(t)
	gas := Hash{0xF1}

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, funded)

	create := rigTx{key: key, fn: "create_object", args: createArgs(owner, 3, strings.Repeat("x", 4000)), reps: []uint16{3}, gasCoin: gas[:]}

	short := create
	short.maxGas = DefaultFeeParams().MinGas
	if verdict := rig.commit(t, rig.sign(short)); verdict.Reason != FailRevert {
		t.Fatalf("want the pod stopped by its budget, got %+v", verdict)
	}
	if tracked := len(rig.dag.tracker.Export()); tracked != 1 {
		t.Fatalf("%d objects tracked after a stopped pod, want the gas coin alone", tracked)
	}
	if rig.pooled == 0 {
		t.Fatal("a stopped pod cost nothing")
	}
	rig.requireConserved(t, funded, gas)

	if verdict := rig.commit(t, rig.sign(create)); !verdict.Success {
		t.Fatalf("the same call under a sufficient budget: %+v", verdict)
	}
}

// TestGasBudget_OutOfBoundsRefused declares budgets on either side of the bounds.
// They hold for the free registration too: it pays nothing, so nothing else limits
// what it could make every node execute.
func TestGasBudget_OutOfBoundsRefused(t *testing.T) {
	const funded = 500_000

	params := DefaultFeeParams()
	key, owner := newAccount(t)
	coin, gas := Hash{0xF2}, Hash{0xF3}
	bls := testRegistrationBLSKey(t, owner)

	calls := map[string]rigTx{
		"paid call": {key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1)},
		"free registration": {key: key, fn: "register_validator", reps: []uint16{0},
			args: encodeRegisterValidatorArgsBorsh([]byte("127.0.0.1:9000"), bls.PublicKeyBytes(), bls.ProveKeyPossession(owner))},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			for _, budget := range []uint64{1, params.MinGas - 1, params.MaxGas + 1, 1 << 63} {
				rig := newCommitRig(t, true)
				rig.fund(coin, owner, funded)
				rig.fund(gas, owner, funded)

				call.maxGas = budget
				if verdict := rig.commit(t, rig.sign(call)); verdict.Reason != FailFee {
					t.Fatalf("max_gas %d: want a refusal, got %+v", budget, verdict)
				}
				rig.requireInStep(t, coin, 1)
				if rigBalance(t, rig, gas) != funded || rig.dag.validators.Contains(owner) {
					t.Fatalf("max_gas %d: a refused transaction took effect", budget)
				}
			}

			for _, budget := range []uint64{params.MinGas, params.MaxGas} {
				rig := newCommitRig(t, true)
				rig.fund(coin, owner, funded)
				rig.fund(gas, owner, funded)

				call.maxGas = budget
				if verdict := rig.commit(t, rig.sign(call)); !verdict.Success {
					t.Fatalf("max_gas %d is within bounds, got %+v", budget, verdict)
				}
			}
		})
	}
}

// TestGasBudget_CallWithoutObjectsPaysForEveryNode sends calls whose references say
// nothing of who runs them: none at all, or only a domain name. The first runs on every
// node, holder or not, so it pays its whole budget like any call that does.
func TestGasBudget_CallWithoutObjectsPaysForEveryNode(t *testing.T) {
	const funded, budget = 500_000, 2000

	key, owner := newAccount(t)
	gas := Hash{0xF4}

	for name, mutable := range map[string][]genesis.ObjectRefData{
		"no reference":  nil,
		"a domain name": {{Domain: "some.name"}},
	} {
		t.Run(name, func(t *testing.T) {
			for _, holds := range []bool{true, false} {
				rig := newCommitRig(t, holds)
				rig.fund(gas, owner, funded)

				rig.commit(t, rig.sign(rigTx{key: key, fn: "nothing", gasCoin: gas[:], mutable: mutable, maxGas: budget}))
				if paid := funded - rigBalance(t, rig, gas); paid != budget*DefaultFeeParams().GasPrice {
					t.Errorf("holder=%v: paid %d for a budget of %d", holds, paid, budget)
				}
				rig.requireConserved(t, funded, gas)
			}
		})
	}
}
