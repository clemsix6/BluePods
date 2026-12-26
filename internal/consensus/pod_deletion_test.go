package consensus

import (
	"reflect"
	"testing"

	"BluePods/internal/types"
)

// supply sums everything a node accounts for: the coins, the reward pool and the
// deposits locked in tracked objects.
func (r *commitRig) supply(t *testing.T, coins ...Hash) uint64 {
	t.Helper()

	total := r.pooled
	for _, id := range coins {
		if r.st.GetObject(id) != nil {
			total += rigBalance(t, r, id)
		}
	}

	for _, entry := range r.dag.tracker.Export() {
		total += entry.Fees
	}

	return total
}

// TestPodCallDeletion_StandsOnlyIfThePodSucceeds declares a coin deleted beside a
// pod call. When the pod succeeds the coin leaves the node and its deposit is
// settled. When it fails nothing was deleted, so its owner still holds a coin they
// can spend, deposit included.
func TestPodCallDeletion_StandsOnlyIfThePodSucceeds(t *testing.T) {
	const (
		funded  = 500_000
		deposit = 1000
	)

	key, owner := newAccount(t)
	kept, source, gas := Hash{0xE1}, Hash{0xE2}, Hash{0xE3}

	setup := func(t *testing.T) *commitRig {
		rig := newCommitRig(t, true)
		for _, id := range []Hash{kept, source, gas} {
			rig.fund(id, owner, funded)
		}
		rig.dag.TrackObject(source, 1, 0, deposit, keyRootKind, owner, [32]byte{})
		rig.st.SetTotalSupply(3*funded + deposit)

		return rig
	}

	call := func(fn string) rigTx {
		return rigTx{key: key, fn: fn, gasCoin: gas[:], mutable: append(refAt(kept, 1), refAt(source, 1)...), deleted: source[:]}
	}

	t.Run("success", func(t *testing.T) {
		rig := setup(t)
		if verdict := rig.commit(t, rig.sign(call("merge"))); !verdict.Success {
			t.Fatalf("merge refused: %+v", verdict)
		}

		if rig.st.GetObject(source) != nil || rig.dag.tracker.getFees(source) != 0 {
			t.Fatal("the merged coin is still there")
		}
		if got := rigBalance(t, rig, kept); got != 2*funded {
			t.Fatalf("merged balance = %d, want %d", got, 2*funded)
		}
		if burned := uint64(3*funded+deposit) - rig.st.TotalSupply(); burned != deposit/20 {
			t.Fatalf("burned %d of a %d deposit, want a twentieth", burned, deposit)
		}
		if got := rig.supply(t, kept, gas); got != rig.st.TotalSupply() {
			t.Fatalf("%d accounted for, the supply is %d", got, rig.st.TotalSupply())
		}
	})

	t.Run("failure", func(t *testing.T) {
		rig := setup(t)
		if verdict := rig.commit(t, rig.sign(call("nothing"))); verdict.Reason != FailRevert {
			t.Fatalf("want a failed execution, got %+v", verdict)
		}

		if got := rig.dag.tracker.getFees(source); got != deposit {
			t.Fatalf("a failed call left a deposit of %d, want %d", got, deposit)
		}
		if got := rig.supply(t, kept, source, gas); got != rig.st.TotalSupply() || got != 3*funded+deposit {
			t.Fatalf("%d accounted for, supply %d, want both at %d", got, rig.st.TotalSupply(), 3*funded+deposit)
		}
		rig.requireInStep(t, source, 2)

		spend := rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(source, 2)}
		if verdict := rig.commit(t, rig.sign(spend)); !verdict.Success {
			t.Fatalf("the owner can no longer spend the coin: %+v", verdict)
		}
	})
}

// TestPodCallDeletion_NeedsEveryNode declares a replicated object deleted beside a
// pod call that only its holders would execute. The others could never learn whether
// it succeeded, so every node refuses it alike and the object stays usable.
func TestPodCallDeletion_NeedsEveryNode(t *testing.T) {
	const deposit = 1000

	key, owner := newAccount(t)
	target, gas := Hash{0xE4}, Hash{0xE5}
	body := replicatedBody(target, owner, 1, borshBytes("before"))
	overwrite := append(target[:], borshBytes("after")...)

	var totals []uint64
	for _, holds := range []bool{true, false} {
		rig := newCommitRig(t, holds)
		rig.fund(gas, owner, 500_000)
		rig.dag.TrackObject(target, 1, 3, deposit, keyRootKind, owner, [32]byte{})
		if holds {
			rig.st.SetObject(body)
		}

		set := rigTx{key: key, fn: "set_object", args: overwrite, gasCoin: gas[:], mutable: refAt(target, 1), objects: [][]byte{body}}
		deleting := set
		deleting.deleted = target[:]

		if verdict := rig.commit(t, rig.sign(deleting)); verdict.Reason != FailOps {
			t.Fatalf("holder=%v: want the deletion refused, got %+v", holds, verdict)
		}
		if version, fees := rig.dag.tracker.getVersion(target), rig.dag.tracker.getFees(target); version != 1 || fees != deposit {
			t.Fatalf("holder=%v: a refused deletion left version %d and deposit %d", holds, version, fees)
		}

		if verdict := rig.commit(t, rig.sign(set)); !verdict.Success {
			t.Fatalf("holder=%v: the object is no longer usable: %+v", holds, verdict)
		}
		totals = append(totals, rig.supply(t, gas))
	}

	if totals[0] != totals[1] {
		t.Fatalf("a holder accounts for %d, a node that executes nothing for %d", totals[0], totals[1])
	}
}

// TestUnusedDeposit_JoinsThePool declares more objects than the pod creates. The
// sender paid a deposit for each, and what no object locks goes to the reward pool,
// in the same amount on a node that stores the created object and on one that does not.
func TestUnusedDeposit_JoinsThePool(t *testing.T) {
	const funded = 500_000

	key, owner := newAccount(t)
	coin, gas := Hash{0xE6}, Hash{0xE7}

	cases := map[string]rigTx{
		"singleton":  {key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0, 0, 0}, gasCoin: gas[:], mutable: refAt(coin, 1)},
		"replicated": {key: key, fn: "create_object", args: createArgs(owner, 3, "body"), reps: []uint16{3, 3}, gasCoin: gas[:]},
	}

	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			var nodes []*commitRig
			for _, holds := range []bool{true, false} {
				rig := newCommitRig(t, holds)
				rig.fund(coin, owner, funded)
				rig.fund(gas, owner, funded)

				created := rig.commitCreation(t, spec)
				if stored := rig.st.GetObject(created) != nil; stored != (holds || name == "singleton") {
					t.Fatalf("holder=%v: created object stored = %v", holds, stored)
				}

				coins := []Hash{coin, gas}
				if name == "singleton" {
					coins = append(coins, created)
				}
				if got := rig.supply(t, coins...); got != 2*funded {
					t.Fatalf("holder=%v: %d funded, %d accounted for", holds, 2*funded, got)
				}

				nodes = append(nodes, rig)
			}

			if nodes[0].pooled != nodes[1].pooled {
				t.Fatalf("pool: %d on a holder, %d elsewhere", nodes[0].pooled, nodes[1].pooled)
			}
			if a, b := nodes[0].dag.tracker.Export(), nodes[1].dag.tracker.Export(); !reflect.DeepEqual(a, b) {
				t.Fatalf("tracker:\nholder    %+v\nelsewhere %+v", a, b)
			}
		})
	}
}

// commitCreation commits a transaction whose pod creates one object, checks that the
// object locks a deposit, and returns its ID.
func (r *commitRig) commitCreation(t *testing.T, spec rigTx) Hash {
	t.Helper()

	atx := r.sign(spec)
	if verdict := r.commit(t, atx); !verdict.Success {
		t.Fatalf("%s refused: %+v", spec.fn, verdict)
	}

	hash := Hash(types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil).HashBytes())
	created := Hash(types.CreatedObjectID(hash, 0))
	if r.dag.tracker.getFees(created) == 0 {
		t.Fatal("the created object locks no deposit")
	}

	return created
}

// TestUnusedDeposit_NothingWithheldCostsNothing declares many creations on a transaction
// that paid no deposit, such as a free registration. With nothing to give back there is
// nothing to look up: one lookup per declared creation would let anyone slow every node
// down for free.
func TestUnusedDeposit_NothingWithheldCostsNothing(t *testing.T) {
	rig := newCommitRig(t, true)
	key, _ := newAccount(t)

	atx := types.GetRootAsAttestedTransaction(rig.sign(rigTx{key: key, fn: "register_validator", reps: make([]uint16, 1000)}), 0)
	tx := atx.Transaction(nil)

	allocs := testing.AllocsPerRun(10, func() {
		if unused := rig.dag.unusedStorage(tx, Hash{0x01}, 0); unused != 0 {
			t.Errorf("%d given back out of a deposit of 0", unused)
		}
	})
	if allocs != 0 {
		t.Errorf("%v allocations to give back nothing: the declared creations are looked up", allocs)
	}
}
