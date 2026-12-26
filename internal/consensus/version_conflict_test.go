package consensus

import (
	"maps"
	"testing"

	"BluePods/internal/genesis"
)

// conflictFunds is what each coin of the tests below holds at the start.
const conflictFunds = 500_000

// TestVersionConflict_PaysItsFee commits the same call at the current version and at a
// stale one, on two identical nodes. The conflict must cost what the call costs and
// change nothing else: its deposit goes to the pool, since it creates no object. Sent
// again, it costs nothing more, and the owner can still use the object.
func TestVersionConflict_PaysItsFee(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas := Hash{0xE1}, Hash{0xE2}

	calls := map[string]rigTx{
		"creation":           {fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}},
		"declared operation": {ops: []genesis.DeclaredOp{reparentTo(coin, owner)}},
	}

	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			commit := func(rig *commitRig, version uint64) (CommittedTx, []byte) {
				call.key, call.gasCoin, call.mutable = key, gas[:], refAt(coin, version)
				atx := rig.sign(call)
				return rig.commit(t, atx), atx
			}

			rigs := [2]*commitRig{newCommitRig(t, true), newCommitRig(t, true)}
			for _, rig := range rigs {
				rig.fund(coin, owner, conflictFunds)
				rig.fund(gas, owner, conflictFunds)
			}
			reference, rig := rigs[0], rigs[1]

			if verdict, _ := commit(reference, 1); !verdict.Success {
				t.Fatalf("the reference call: %+v", verdict)
			}
			price := conflictFunds - rigBalance(t, reference, gas)

			verdict, conflict := commit(rig, 7)
			if verdict.Success || verdict.Reason != FailVersion {
				t.Fatalf("want a version conflict, got %+v", verdict)
			}
			if paid := conflictFunds - rigBalance(t, rig, gas); paid != price || paid == 0 {
				t.Fatalf("the conflict cost %d, the call costs %d", paid, price)
			}
			rig.requireInStep(t, coin, 1)
			rig.requireConserved(t, 2*conflictFunds, coin, gas)

			rig.requireNoTrace(t, 1, conflict, FailNone)

			split := rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, 1), terms: genesis.NewTerms(0)}
			if verdict := rig.commit(t, rig.sign(split)); !verdict.Success {
				t.Fatalf("the owner can no longer use the coin: %+v", verdict)
			}
		})
	}
}

// TestVersionConflict_PriceIgnoresTheWrapper wraps one stale transaction in every way
// a stranger could, on a node that holds the object and on another. The sender signed
// none of that, so it must not move what they pay. A wrapper with more copies than the
// transaction has references is refused for free, and the genuine one still pays after it.
func TestVersionConflict_PriceIgnoresTheWrapper(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	wrappers := map[string]struct {
		objects  [][]byte // objects are the copies attached to the transaction
		overfull bool     // overfull marks more copies than the transaction has references
	}{
		"genuine copy":         {objects: [][]byte{f.body}},
		"no copy":              {},
		"another object":       {objects: [][]byte{f.otherBody}},
		"unnamed object added": {objects: [][]byte{f.body, f.otherBody}, overfull: true},
		"copy sent twice":      {objects: [][]byte{f.body, f.body}, overfull: true},
	}

	for name, wrapper := range wrappers {
		for _, holds := range []bool{true, false} {
			rig := f.rig(t, holds)
			rig.dag.TrackObject(f.target, 2, 3, 0, keyRootKind, owner)

			call := rigTx{key: key, fn: "nothing", gasCoin: f.gas[:], mutable: refAt(f.target, 1), objects: wrapper.objects, terms: genesis.NewTerms(0)}
			if wrapper.overfull {
				if verdict := rig.commit(t, rig.sign(call)); verdict.Reason != FailAuth || rigBalance(t, rig, f.gas) != 500_000 {
					t.Fatalf("%s, holder=%v: want a free refusal, got %+v and %d left", name, holds, verdict, rigBalance(t, rig, f.gas))
				}
				call.objects = [][]byte{f.body}
			}

			verdict := rig.commit(t, rig.sign(call))
			if verdict.Reason != FailVersion {
				t.Fatalf("%s, holder=%v: want a version conflict, got %+v", name, holds, verdict)
			}

			// The rig gives replicated objects no holder, which leaves only the transit
			// of the one replicated object the transaction names.
			want := DefaultFeeParams().TransitFee
			if paid := 500_000 - rigBalance(t, rig, f.gas); paid != want {
				t.Errorf("%s, holder=%v: paid %d, want %d", name, holds, paid, want)
			}
		}
	}
}

// TestVersionConflict_CoinCannotPay commits conflicts whose fee cannot be taken in
// full. The verdict stays the conflict, what the coin held is pooled, and a coin that
// belongs to someone else is left alone.
func TestVersionConflict_CoinCannotPay(t *testing.T) {
	key, owner := newAccount(t)
	_, stranger := newAccount(t)
	coin, poor, foreign := Hash{0xE3}, Hash{0xE4}, Hash{0xE5}

	for name, tc := range map[string]struct {
		gas  []byte // gas is the coin the transaction names, nil for none
		left uint64 // left is what remains in the poor coin afterwards
	}{
		"poor coin":      {gas: poor[:], left: 0},
		"foreign coin":   {gas: foreign[:], left: 5},
		"no coin at all": {left: 5},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newCommitRig(t, true)
			rig.fund(coin, owner, conflictFunds)
			rig.fund(poor, owner, 5)
			rig.fund(foreign, stranger, conflictFunds)
			before := rig.stored(t)

			verdict := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: tc.gas, mutable: refAt(coin, 7)}))
			if verdict.Reason != FailVersion {
				t.Fatalf("want a version conflict, got %+v", verdict)
			}

			if got := rigBalance(t, rig, poor); got != tc.left {
				t.Errorf("the poor coin holds %d, want %d", got, tc.left)
			}
			if rigBalance(t, rig, foreign) != conflictFunds {
				t.Error("someone else's coin paid for the conflict")
			}
			rig.requireConserved(t, 2*conflictFunds+5, coin, poor, foreign)

			if tc.left == 5 && len(rig.stored(t)) != len(before)+1 {
				t.Error("a conflict nobody could charge left more than its own record")
			}
			if maps.Equal(rig.stored(t), before) {
				t.Error("the conflict was not recorded, so it could be judged again")
			}
		})
	}
}
