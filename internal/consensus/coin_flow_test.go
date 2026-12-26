package consensus

import (
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/state"
	"BluePods/internal/types"
)

// recount fails unless the coins themselves add up to the counter the protocol
// keeps. after names the step that ran last.
func (r *commitRig) recount(t *testing.T, after string) {
	t.Helper()

	total, err := state.CountCoins(r.dag.store.db)
	if err != nil {
		t.Fatalf("after %s: recount: %v", after, err)
	}

	if want := r.st.CoinsTotal(); total != want {
		t.Fatalf("after %s: the coins hold %d, the counter says %d", after, total, want)
	}
}

// ref references an object at the version its stored body carries.
func (r *commitRig) ref(t *testing.T, id Hash) genesis.ObjectRefData {
	t.Helper()

	return genesis.ObjectRefData{ID: id, Version: r.bodyVersion(t, id)}
}

// TestCoinFlow_RecountMatchesTheCounter walks coins through everything the protocol
// does to them, refusals included, and recounts them at each step.
func TestCoinFlow_RecountMatchesTheCounter(t *testing.T) {
	key, owner := newAccount(t)
	gas, main := Hash{0xA1}, Hash{0xA2}

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 1_000_000)
	rig.fund(main, owner, 500_000)
	rig.recount(t, "funding")
	rig.registered(t, rigTx{key: key})

	step := func(name string, ok bool, spec rigTx) {
		t.Helper()

		spec.key, spec.gasCoin = key, gas[:]
		if v := rig.commit(t, rig.sign(spec)); v.Success != ok {
			t.Fatalf("%s: verdict %+v, want success %v", name, v, ok)
		}

		rig.recount(t, name)
	}
	refs := func(ids ...Hash) []genesis.ObjectRefData {
		list := make([]genesis.ObjectRefData, len(ids))
		for i, id := range ids {
			list[i] = rig.ref(t, id)
		}

		return list
	}

	part := rig.created(t, rigTx{key: key, fn: "split", args: splitArgs(40_000, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refs(main)})
	rig.recount(t, "split")
	object := rig.created(t, rigTx{key: key, fn: "create_object", args: createObjectArgs(owner, 0, plain[4:]), reps: []uint16{0}, gasCoin: gas[:]})
	rig.recount(t, "create_object")

	step("split past the balance", false, rigTx{fn: "split", args: splitArgs(forged, owner), reps: []uint16{0}, mutable: refs(main)})
	step("merge with an object", false, rigTx{fn: "merge", mutable: refs(main, object)})
	step("bond", true, rigTx{fn: "bond", args: amountArgs(30_000), mutable: refs(main)})
	step("bond past the balance", false, rigTx{fn: "bond", args: amountArgs(forged), mutable: refs(main)})
	step("unbond", true, rigTx{fn: "unbond", args: amountArgs(10_000), mutable: refs(main)})
	step("delegate", true, rigTx{fn: "delegate", args: delegateArgs(owner, 20_000), mutable: refs(main)})
	step("delegate again", true, rigTx{fn: "delegate", args: delegateArgs(owner, 5_000), mutable: refs(main)})
	step("undelegate", true, rigTx{fn: "undelegate", args: owner[:], mutable: refs(main)})
	step("delete a funded coin", false, rigTx{ops: []genesis.DeclaredOp{{Kind: deleteOp, ObjectID: part[:]}}, mutable: refs(part)})
	step("merge", true, rigTx{fn: "merge", mutable: refs(main, part)})
	step("delete the emptied coin", true, rigTx{ops: []genesis.DeclaredOp{{Kind: deleteOp, ObjectID: part[:]}}, mutable: refs(part)})
	step("delete the object", true, rigTx{ops: []genesis.DeclaredOp{{Kind: deleteOp, ObjectID: object[:]}}, mutable: refs(object)})

	if got := rig.balance(main); got != 500_000-20_000 {
		t.Errorf("the coin ends with %d, want what it started with less the 20000 still bonded", got)
	}
}

// TestStake_RefusedOperationSaysSo verifies a stake operation that moves nothing
// is reported failed, and leaves its coin as usable as before.
func TestStake_RefusedOperationSaysSo(t *testing.T) {
	key, owner := newAccount(t)
	stranger := Hash{0xEE}
	gas, coin := Hash{0xB1}, Hash{0xB2}
	trailing := append(amountArgs(100), 0)

	cases := []struct {
		name string // name describes the refusal
		spec rigTx  // spec is the operation, on the coin under test
	}{
		{"bond past the balance", rigTx{fn: "bond", args: amountArgs(50_001)}},
		{"bond nothing", rigTx{fn: "bond", args: amountArgs(0)}},
		{"bond with trailing bytes", rigTx{fn: "bond", args: trailing}},
		{"bond that also creates", rigTx{fn: "bond", args: amountArgs(100), reps: []uint16{0}}},
		{"bond that also deletes", rigTx{fn: "bond", args: amountArgs(100), deleted: coin[:]}},
		{"unbond more than bonded", rigTx{fn: "unbond", args: amountArgs(1)}},
		{"unbond with trailing bytes", rigTx{fn: "unbond", args: trailing}},
		{"delegate to a stranger", rigTx{fn: "delegate", args: delegateArgs(stranger, 100)}},
		{"delegate past the balance", rigTx{fn: "delegate", args: delegateArgs(owner, 50_001)}},
		{"delegate with trailing bytes", rigTx{fn: "delegate", args: append(delegateArgs(owner, 100), 0)}},
		{"undelegate with no position", rigTx{fn: "undelegate", args: owner[:]}},
		{"bond with a second coin", rigTx{fn: "bond", args: amountArgs(100), mutable: append(refAt(coin, 1), refAt(gas, 1)...)}},
		{"bond with a name the pod cannot read", rigTx{fn: "bond", args: amountArgs(100), mutable: append(refAt(coin, 1), genesis.ObjectRefData{Domain: "\xff"})}},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			rig := newCommitRig(t, true)
			rig.fund(gas, owner, 100_000)
			rig.fund(coin, owner, 50_000)
			rig.registered(t, rigTx{key: key})

			c.spec.key, c.spec.gasCoin = key, gas[:]
			if c.spec.mutable == nil {
				c.spec.mutable = refAt(coin, 1)
			}

			paid, pooled := rig.balance(gas), rig.pooled
			if v := rig.commit(t, rig.sign(c.spec)); v.Success || v.Reason != FailStake {
				t.Fatalf("verdict = %+v, want a refused stake operation", v)
			}

			paid -= rig.balance(gas)
			if pooled = rig.pooled - pooled; paid == 0 || pooled != paid {
				t.Fatalf("the refusal cost %d and the reward pool received %d", paid, pooled)
			}

			info := rig.dag.validators.Get(owner)
			if rig.balance(coin) != 50_000 || info.SelfStake != 0 || info.DelegatedTotal != 0 {
				t.Fatalf("a refused operation moved stake: coin %d, bonded %d, delegated %d", rig.balance(coin), info.SelfStake, info.DelegatedTotal)
			}

			next := rigTx{key: key, fn: "bond", args: amountArgs(50_000), gasCoin: gas[:], mutable: refAt(coin, 1)}
			if v := rig.commit(t, rig.sign(next)); !v.Success {
				t.Fatalf("the coin is unusable after the refusal: %+v", v)
			}
		})
	}
}

// TestCopiedSystemPodCannotMint verifies the right to create coins belongs to one
// pod, not to its code: the same program published by anyone else is refused.
func TestCopiedSystemPodCannotMint(t *testing.T) {
	key, owner := newAccount(t)
	gas, coin := Hash{0xC1}, Hash{0xC2}

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 100_000)
	rig.fund(coin, owner, 50_000)
	rig.st.SetSystemPod(Hash{0x5D})

	split := rigTx{key: key, fn: "split", args: splitArgs(10, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1)}
	if v := rig.commit(t, rig.sign(split)); v.Success || rig.balance(coin) != 50_000 {
		t.Fatalf("verdict = %+v, coin = %d, want a refusal that moves nothing", v, rig.balance(coin))
	}

	rig.recount(t, "the refused split")
}

// TestGenesisCoinIsACoin verifies the coin every other one descends from.
func TestGenesisCoinIsACoin(t *testing.T) {
	network := genesis.Network{Coins: []genesis.Coin{{Owner: genesis.Hex32{0x01}, Amount: 700}}}
	seeded := network.InitialState()

	balance, err := types.CoinBalance(types.GetRootAsObject(seeded.Coins[0], 0))
	if err != nil || balance != 700 {
		t.Fatalf("balance = %d, err = %v, want 700", balance, err)
	}
}
