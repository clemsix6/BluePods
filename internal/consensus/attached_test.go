package consensus

import (
	"bytes"
	"encoding/binary"
	"testing"

	"BluePods/internal/types"
)

// attachedCase is one way to wrap a transaction whose attached objects are not the
// replicated objects it names.
type attachedCase struct {
	name   string   // name says what is wrong with the wrapper
	tx     rigTx    // tx carries the references and the wrapper under test
	honest [][]byte // honest is what the wrapper should have carried
}

// attachedFixture is the committed state every attachment test starts from: a
// replicated object and a coin that belong to owner, and another replicated object.
type attachedFixture struct {
	owner              Hash   // owner owns everything below
	target, other      Hash   // target and other are replicated objects
	coin, gas          Hash   // coin and gas are singletons
	body, otherBody    []byte // body and otherBody are the replicated objects as holders store them
	coinBody, unproven []byte // coinBody is the coin's stored body, unproven a copy of target nobody signed
}

// newAttachedFixture describes the committed state for owner.
func newAttachedFixture(owner Hash) attachedFixture {
	f := attachedFixture{owner: owner, target: Hash{0xA1}, other: Hash{0xA2}, coin: Hash{0xA3}, gas: Hash{0xA4}}
	f.body = replicatedBody(f.target, owner, 1, borshBytes("genuine"))
	f.otherBody = replicatedBody(f.other, owner, 1, borshBytes("other"))
	f.unproven = replicatedBody(f.target, owner, 1, borshBytes("forged"))
	f.coinBody = buildTestCoinObject(f.coin, 500_000, owner, 0)

	return f
}

// rig builds a node in that state, holding the replicated bodies or not.
func (f attachedFixture) rig(t *testing.T, holds bool) *commitRig {
	t.Helper()

	rig := newCommitRig(t, holds)
	rig.fund(f.coin, f.owner, 500_000)
	rig.fund(f.gas, f.owner, 500_000)
	rig.dag.validators.Add(f.owner, "", [48]byte{})

	for _, body := range [][]byte{f.body, f.otherBody} {
		obj := types.GetRootAsObject(body, 0)
		rig.dag.TrackObject(Hash(obj.IdBytes()), obj.Version(), obj.Replication(), 0, keyRootKind, f.owner)
		if holds {
			rig.st.SetObject(body)
		}
	}

	return rig
}

// attachedCases lists the wrappers that must be refused.
func (f attachedFixture) attachedCases() []attachedCase {
	overwrite := append(bytes.Clone(f.target[:]), borshBytes("after")...)
	set := rigTx{fn: "set_object", args: overwrite, mutable: refAt(f.target, 1)}
	bond := rigTx{fn: "bond", args: binary.LittleEndian.AppendUint64(nil, 5000), mutable: append(refAt(f.coin, 1), refAt(f.target, 1)...)}
	split := rigTx{fn: "split", args: splitArgs(1000, f.owner), reps: []uint16{0}, mutable: refAt(f.coin, 1)}
	pair := set
	pair.mutable = append(refAt(f.target, 1), refAt(f.other, 1)...)
	read := set
	read.read = refAt(f.other, 1)

	with := func(tx rigTx, proofs []rigProof, objects ...[]byte) rigTx {
		tx.objects, tx.proofs = objects, proofs
		return tx
	}

	thief := Hash{0xBB}
	stolen := replicatedBody(f.target, thief, 1, borshBytes("genuine"))
	stale := replicatedBody(f.target, f.owner, 0, borshBytes("genuine"))
	richCoin := buildTestCoinObject(f.coin, 1<<40, f.owner, 0)
	shardedCoin := buildTestCoinObject(f.coin, 500_000, f.owner, 10)
	noProof, genuine := []rigProof{}, [][]byte{f.body}
	both := [][]byte{f.body, f.otherBody}

	return []attachedCase{
		{"copy without a proof", with(set, noProof, f.body), genuine},
		{"content the holders never signed", with(set, genuineProofs(f.body), f.unproven), genuine},
		{"owner the holders never signed", with(set, genuineProofs(f.body), stolen), genuine},
		{"proof of another object", with(set, genuineProofs(f.otherBody), f.body), genuine},
		{"proof of another object, renamed", with(set, []rigProof{{id: f.target, signed: f.otherBody}}, f.body), genuine},
		{"genuine copy of an older version", with(set, nil, stale), genuine},
		{"named object left out", with(set, nil), genuine},
		{"named object left out of a bond", with(bond, nil), genuine},
		{"unnamed object in its place", with(set, nil, f.otherBody), genuine},
		{"unnamed object beside it", with(set, nil, f.body, f.otherBody), genuine},
		{"same object twice", with(set, nil, f.body, f.body), genuine},
		{"second copy hiding behind the proof", with(set, genuineProofs(f.body), f.body, f.unproven), genuine},
		{"singleton with a forged balance", with(split, noProof, richCoin), nil},
		{"singleton claiming to be replicated", with(split, noProof, shardedCoin), nil},
		{"singleton under a proof", with(split, nil, f.coinBody), nil},
		{"copies in another order", with(pair, nil, f.otherBody, f.body), both},
		{"proofs in another order", with(pair, genuineProofs(f.otherBody, f.body), f.body, f.otherBody), both},
		{"read object left out", with(read, nil, f.body), both},
		{"read object without a proof", with(read, genuineProofs(f.body), f.body, f.otherBody), both},
		{"read object ahead of the mutable one", with(read, nil, f.otherBody, f.body), both},
	}
}

// TestAttachedObjects_BadWrapperRefusedEverywhere commits each wrong wrapper on a
// holder and on a node without the bodies. Both must refuse it without charging or
// touching anything, and must still accept the same signed transaction afterwards
// under an honest wrapper: the sender signs the transaction, never the wrapper.
func TestAttachedObjects_BadWrapperRefusedEverywhere(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	for _, tc := range f.attachedCases() {
		t.Run(tc.name, func(t *testing.T) {
			for _, holds := range []bool{true, false} {
				rig := f.rig(t, holds)
				spec := tc.tx
				spec.key, spec.gasCoin = key, f.gas[:]

				if verdict := rig.commit(t, rig.sign(spec)); verdict.Success || verdict.Reason != FailAuth {
					t.Fatalf("holder=%v: want the wrapper refused, got %+v", holds, verdict)
				}
				f.requireUntouched(t, rig, holds)

				spec.objects, spec.proofs = tc.honest, nil
				if verdict := rig.commit(t, rig.sign(spec)); !verdict.Success {
					t.Fatalf("holder=%v: the honest wrapper of the same transaction is refused: %+v", holds, verdict)
				}
			}
		})
	}
}

// requireUntouched fails if a refused wrapper changed anything.
func (f attachedFixture) requireUntouched(t *testing.T, rig *commitRig, holds bool) {
	t.Helper()

	for _, id := range []Hash{f.target, f.other, f.coin, f.gas} {
		if version := rig.dag.tracker.getVersion(id); version != 1 {
			t.Errorf("a refused wrapper moved %x to version %d", id[:4], version)
		}
	}

	if stake := rig.dag.validators.Get(f.owner).SelfStake; stake != 0 {
		t.Errorf("a refused wrapper bonded %d", stake)
	}

	for _, id := range []Hash{f.coin, f.gas} {
		if balance := rigBalance(t, rig, id); balance != 500_000 {
			t.Errorf("a refused wrapper left coin %x at %d", id[:4], balance)
		}
	}

	if holds && !bytes.Equal(rig.st.GetObject(f.target), f.body) {
		t.Error("a refused wrapper rewrote the replicated object")
	}
}

// TestAttachedObjects_StaleReferenceStaysAVersionConflict names a replicated object
// at a version that has moved on, or that no longer exists. The copy its holders
// signed back then is genuine, so the verdict the client acts on is the conflict.
func TestAttachedObjects_StaleReferenceStaysAVersionConflict(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	for name, move := range map[string]func(*commitRig){
		"moved on": func(rig *commitRig) { rig.dag.TrackObject(f.target, 2, 3, 0, keyRootKind, owner) },
		"deleted":  func(rig *commitRig) { rig.dag.tracker.deleteObject(f.target) },
	} {
		t.Run(name, func(t *testing.T) {
			rig := f.rig(t, false)
			move(rig)

			verdict := rig.commit(t, rig.sign(rigTx{key: key, fn: "nothing", gasCoin: f.gas[:],
				mutable: refAt(f.target, 1), objects: [][]byte{f.body}}))
			if verdict.Success || verdict.Reason != FailVersion {
				t.Fatalf("want a version conflict, got %+v", verdict)
			}
		})
	}
}
