package consensus

import (
	"bytes"
	"encoding/binary"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// parentedBy hangs a child under id, so id cannot be deleted.
func (r *commitRig) parentedBy(id Hash) {
	r.dag.TrackObject(Hash{0xCC}, 0, 0, 0, objectParentKind, id)
}

// requireInStep fails unless the version clients read in the stored object is the
// one the next transaction will be checked against, and is want.
func (r *commitRig) requireInStep(t *testing.T, id Hash, want uint64) {
	t.Helper()

	tracked, stored := r.dag.tracker.getVersion(id), r.bodyVersion(t, id)
	if tracked != want || stored != want {
		t.Fatalf("object %x: tracker at version %d, stored body at %d, want both at %d", id[:4], tracked, stored, want)
	}
}

// reparentTo builds the declared operation that hands an object to a key.
func reparentTo(id, owner Hash) genesis.DeclaredOp {
	return genesis.DeclaredOp{Kind: reparentOp, ObjectID: id[:], TargetKind: keyRootKind, Target: owner[:]}
}

// TestRejectedTx_ObjectStaysUsable commits a transaction that must fail and
// checks its owner can still use the object it named, reading the version where
// every client reads it: in the object. A transaction every node rejects leaves
// the version alone, so it cannot even invalidate a transaction the owner has
// already signed; one that fails in the pod consumes a version. Whatever the
// failure, the fee paid ends in the reward pool, deposit included.
func TestRejectedTx_ObjectStaysUsable(t *testing.T) {
	victimKey, victim := newAccount(t)
	attackerKey, attacker := newAccount(t)

	target, victimGas := Hash{0xC1}, Hash{0xC2}
	own, attackerGas := Hash{0xC3}, Hash{0xC4}

	const funded = 1 // funded is the version a funded coin starts at

	steal := splitArgs(1, attacker)
	badPoP := encodeRegisterValidatorArgsBorsh([]byte("127.0.0.1:9000"), make([]byte, 48), make([]byte, 96))

	cases := []struct {
		name   string     // name is the rejection under test
		tx     rigTx      // tx is the transaction that must fail
		reason FailReason // reason is the verdict expected for it
		after  uint64     // after is the version the object must be at afterwards
	}{
		{"not the owner", rigTx{key: attackerKey, fn: "split", args: steal, reps: []uint16{0},
			gasCoin: attackerGas[:], mutable: refAt(target, funded)}, FailOwner, funded},
		{"not the owner of the second reference", rigTx{key: attackerKey, fn: "merge",
			gasCoin: attackerGas[:], mutable: append(refAt(own, funded), refAt(target, funded)...)}, FailOwner, funded},
		{"no gas coin", rigTx{key: attackerKey, fn: "split", args: steal, reps: []uint16{0},
			mutable: refAt(target, funded)}, FailFee, funded},
		{"someone else's gas coin", rigTx{key: attackerKey, fn: "split", args: steal, reps: []uint16{0},
			gasCoin: victimGas[:], mutable: refAt(target, funded)}, FailFee, funded},
		{"registration naming a foreign object", rigTx{key: attackerKey, fn: "register_validator", args: make([]byte, 12), reps: []uint16{0},
			mutable: refAt(target, funded)}, FailOwner, funded},
		{"registration without proof of possession", rigTx{key: victimKey, fn: "register_validator", args: badPoP, reps: []uint16{0},
			gasCoin: victimGas[:], mutable: refAt(target, funded)}, FailAuth, funded},
		{"transfer of a foreign object", rigTx{key: attackerKey, gasCoin: attackerGas[:], mutable: refAt(target, funded),
			ops: []genesis.DeclaredOp{reparentTo(target, attacker)}}, FailOps, funded},
		{"valid transfer naming a foreign object", rigTx{key: attackerKey, gasCoin: attackerGas[:],
			mutable: append(refAt(own, funded), refAt(target, funded)...),
			ops:     []genesis.DeclaredOp{reparentTo(own, attacker)}}, FailOps, funded},
		{"domain operation naming a foreign object", rigTx{key: attackerKey, gasCoin: attackerGas[:], mutable: refAt(target, funded),
			ops: []genesis.DeclaredOp{{Kind: domainRegisterOp, Name: "name", ObjectID: own[:], TermEpochs: 1}}}, FailOps, funded},
		{"deletion of a parent", rigTx{key: victimKey, fn: "merge", reps: []uint16{0}, gasCoin: victimGas[:],
			mutable: refAt(target, funded), deleted: target[:]}, FailOps, funded},
		{"pod error", rigTx{key: victimKey, fn: "split", args: splitArgs(1<<60, victim), reps: []uint16{0},
			gasCoin: victimGas[:], mutable: refAt(target, funded)}, FailRevert, funded + 1},
		{"unknown pod function", rigTx{key: victimKey, fn: "nothing", gasCoin: victimGas[:],
			mutable: refAt(target, funded)}, FailRevert, funded + 1},
		{"pod creating more than declared", rigTx{key: victimKey, fn: "split", args: splitArgs(1, victim),
			gasCoin: victimGas[:], mutable: refAt(target, funded)}, FailRevert, funded + 1},
		{"pod error on an object named twice", rigTx{key: victimKey, fn: "nothing", gasCoin: victimGas[:],
			mutable: append(refAt(target, funded), refAt(target, funded)...)}, FailRevert, funded + 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rig := newCommitRig(t, true)
			rig.fund(target, victim, 500_000)
			rig.fund(victimGas, victim, 500_000)
			rig.fund(own, attacker, 500_000)
			rig.fund(attackerGas, attacker, 500_000)
			if tc.tx.deleted != nil {
				rig.parentedBy(target)
			}

			doomed := rig.sign(tc.tx)
			if verdict := rig.commit(t, doomed); verdict.Success || verdict.Reason != tc.reason {
				t.Fatalf("want a failure with reason %v, got %+v", tc.reason, verdict)
			}
			rig.requireInStep(t, target, tc.after)
			rig.requireInStep(t, own, funded)
			rig.requireConserved(t, 2_000_000, target, victimGas, own, attackerGas)

			gasLeft := rigBalance(t, rig, victimGas)
			rig.dag.executeTx(types.GetRootAsAttestedTransaction(doomed, 0), 1, Hash{}, nil, Hash{})
			rig.requireInStep(t, target, tc.after)
			if again := rigBalance(t, rig, victimGas); again != gasLeft {
				t.Fatalf("the rejected transaction was charged again on replay: %d then %d", gasLeft, again)
			}

			follow := rigTx{key: victimKey, fn: "split", args: splitArgs(1000, victim), reps: []uint16{0},
				gasCoin: victimGas[:], mutable: refAt(target, rig.bodyVersion(t, target))}
			if verdict := rig.commit(t, rig.sign(follow)); !verdict.Success {
				t.Fatalf("the owner can no longer use the object: %+v", verdict)
			}
			rig.requireInStep(t, target, tc.after+1)
			if got := rigBalance(t, rig, target); got != 499_000 {
				t.Fatalf("balance after the owner's split = %d, want 499000", got)
			}
		})
	}
}

// rigBalance reads a stored coin's balance.
func rigBalance(t *testing.T, rig *commitRig, id Hash) uint64 {
	t.Helper()

	balance, err := readCoinBalance(rig.st.GetObject(id))
	if err != nil {
		t.Fatalf("read balance: %v", err)
	}

	return balance
}

// requireConserved fails unless what the coins no longer hold went to the reward
// pool: a transaction that created nothing has no deposit to lock.
func (r *commitRig) requireConserved(t *testing.T, funded uint64, coins ...Hash) {
	t.Helper()

	held := r.pooled
	for _, id := range coins {
		held += rigBalance(t, r, id)
	}

	if held != funded {
		t.Fatalf("%d funded, %d left between the coins and the reward pool", funded, held)
	}
}

// TestFailedExecution_HolderAndNonHolderAgree runs a failing pod call on a
// replicated object through a node that holds it and one that does not. Only the
// holder executes and learns of the failure, so both must advance the version, and
// the owner's next transaction must commit on both.
func TestFailedExecution_HolderAndNonHolderAgree(t *testing.T) {
	key, owner := newAccount(t)
	target, gas := Hash{0xD1}, Hash{0xD2}
	content := borshBytes("before")

	holder, other := newCommitRig(t, true), newCommitRig(t, false)
	for _, rig := range []*commitRig{holder, other} {
		rig.fund(gas, owner, 500_000)
		rig.dag.TrackObject(target, 1, 3, 0, keyRootKind, owner)
	}
	holder.st.SetObject(replicatedBody(target, owner, 1, content))

	failing := rigTx{key: key, fn: "nothing", gasCoin: gas[:], mutable: refAt(target, 1),
		objects: [][]byte{replicatedBody(target, owner, 1, content)}}
	if verdict := holder.commit(t, holder.sign(failing)); verdict.Reason != FailRevert {
		t.Fatalf("holder: want a failed execution, got %+v", verdict)
	}
	other.commit(t, other.sign(failing))

	holder.requireInStep(t, target, 2)
	if got := other.dag.tracker.getVersion(target); got != 2 {
		t.Fatalf("the node that did not execute is at version %d, the holder at 2", got)
	}

	next := rigTx{key: key, fn: "set_object", args: append(target[:], borshBytes("after")...), gasCoin: gas[:],
		mutable: refAt(target, 2), objects: [][]byte{holder.st.GetObject(target)}}
	for _, rig := range []*commitRig{holder, other} {
		if verdict := rig.commit(t, rig.sign(next)); !verdict.Success {
			t.Fatalf("the owner can no longer use the object: %+v", verdict)
		}
	}

	holder.requireInStep(t, target, 3)
	stored := types.GetRootAsObject(holder.st.GetObject(target), 0).ContentBytes()
	if !bytes.Equal(stored, borshBytes("after")) {
		t.Fatalf("content = %q, want the second transaction's", stored)
	}
}

// TestOwnershipVerdict_IgnoresTheCarriedCopy presents a foreign replicated object
// under a rewritten owner. The verdict must come from the tracker, so it is a
// rejection on a holder and on a node without the body alike.
func TestOwnershipVerdict_IgnoresTheCarriedCopy(t *testing.T) {
	key, attacker := newAccount(t)
	_, victim := newAccount(t)
	target, gas := Hash{0xE1}, Hash{0xE2}

	for _, holds := range []bool{true, false} {
		rig := newCommitRig(t, holds)
		rig.fund(gas, attacker, 500_000)
		rig.store(replicatedBody(target, victim, 1, borshBytes("mine")))

		verdict := rig.commit(t, rig.sign(rigTx{key: key, fn: "set_object", args: append(target[:], borshBytes("taken")...),
			gasCoin: gas[:], mutable: refAt(target, 1), objects: [][]byte{replicatedBody(target, attacker, 1, borshBytes("mine"))}}))
		if verdict.Success || verdict.Reason != FailOwner {
			t.Fatalf("holder=%v: want an ownership rejection, got %+v", holds, verdict)
		}

		rig.requireInStep(t, target, 1)
	}
}

// TestOwnershipVerdict_SameWithoutTheBody names a replicated object the
// transaction does not carry. A holder can look its body up and another node
// cannot, so the stake it bonds would differ if the verdict read the body.
func TestOwnershipVerdict_SameWithoutTheBody(t *testing.T) {
	key, owner := newAccount(t)
	coin, gas, target := Hash{0xF1}, Hash{0xF2}, Hash{0xF3}

	bonded := func(holds bool) uint64 {
		rig := newCommitRig(t, holds)
		rig.fund(coin, owner, 500_000)
		rig.fund(gas, owner, 500_000)
		rig.dag.validators.Add(owner, "", [48]byte{})
		rig.dag.TrackObject(target, 1, 3, 0, keyRootKind, owner)
		if holds {
			rig.st.SetObject(replicatedBody(target, owner, 1, borshBytes("body")))
		}

		rig.commit(t, rig.sign(rigTx{key: key, fn: "bond", args: binary.LittleEndian.AppendUint64(nil, 5000),
			gasCoin: gas[:], mutable: append(refAt(coin, 1), refAt(target, 1)...)}))

		return rig.dag.validators.Get(owner).SelfStake
	}

	if holder, other := bonded(true), bonded(false); holder != other {
		t.Fatalf("stake diverges: %d on a holder, %d on another node", holder, other)
	}
}

// TestOwnershipVerdict_NestedObjectRefused checks a pod call cannot reach an object
// hung under another object, even for the key its parent chain ends at.
func TestOwnershipVerdict_NestedObjectRefused(t *testing.T) {
	key, owner := newAccount(t)
	parent, nested, gas := Hash{0x91}, Hash{0x92}, Hash{0x93}

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 500_000)
	rig.fund(parent, owner, 500_000)
	rig.st.SetObject(buildTestCoinObject(nested, 500_000, parent, 0))
	rig.dag.TrackObject(nested, 1, 0, 0, objectParentKind, parent)

	verdict := rig.commit(t, rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1, owner), reps: []uint16{0},
		gasCoin: gas[:], mutable: refAt(nested, 1)}))
	if verdict.Success || verdict.Reason != FailOwner {
		t.Fatalf("want an ownership rejection, got %+v", verdict)
	}
	rig.requireInStep(t, nested, 1)
}

// replicatedBody builds the stored body of an object replicated on three nodes.
func replicatedBody(id, owner Hash, version uint64, content []byte) []byte {
	builder := flatbuffers.NewBuilder(256)
	idVec := builder.CreateByteVector(id[:])
	ownerVec := builder.CreateByteVector(owner[:])
	contentVec := builder.CreateByteVector(content)

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, version)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddReplication(builder, 3)
	types.ObjectAddContent(builder, contentVec)
	builder.Finish(types.ObjectEnd(builder))

	return builder.FinishedBytes()
}

// borshBytes encodes a Borsh byte vector, the system pod's generic object content.
func borshBytes(s string) []byte {
	return append(binary.LittleEndian.AppendUint32(nil, uint32(len(s))), s...)
}
