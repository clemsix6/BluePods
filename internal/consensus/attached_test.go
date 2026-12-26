package consensus

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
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
		rig.dag.TrackObject(Hash(obj.IdBytes()), obj.Version(), obj.Replication(), 0, keyRootKind, f.owner, trackedContentHash(body))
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
	lone := objectBody(f.target, f.owner, 1, 1, borshBytes("genuine"))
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
		{"copy that claims a single holder", with(set, nil, lone), genuine},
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
		{"copies in another order, proofs in theirs", with(pair, genuineProofs(f.body, f.otherBody), f.otherBody, f.body), both},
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

				// A stake operation names its coin alone, so an honest wrapper only gets
				// the bond as far as that rule.
				want := FailNone
				if spec.fn == "bond" {
					want = FailStake
				}

				spec.objects, spec.proofs = tc.honest, nil
				if verdict := rig.commit(t, rig.sign(spec)); verdict.Reason != want {
					t.Fatalf("holder=%v: the honest wrapper of the same transaction gets %+v, want %v", holds, verdict, want)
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
		"moved on": func(rig *commitRig) { rig.dag.TrackObject(f.target, 2, 3, 0, keyRootKind, owner, [32]byte{}) },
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

// TestAttachedObjects_NodesStayInAgreement commits two wrappers that would split the
// network, on a holder and on another node. A replicated object left out of a
// transaction every node executes sits in its holders' stores alone, so only they
// would hand it to the pod. A singleton attached as if it were replicated would make
// the nodes that are not its supposed holders skip an execution they all owe. Both
// nodes must refuse the wrapper, then agree again on the honest one.
func TestAttachedObjects_NodesStayInAgreement(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)
	single := Hash{0xA5}

	split := rigTx{key: key, fn: "split", args: splitArgs(400, owner), reps: []uint16{0}, gasCoin: f.gas[:],
		mutable: append(refAt(f.target, 1), refAt(f.coin, 1)...)}
	relabelled := rigTx{key: key, fn: "set_object", args: append(bytes.Clone(single[:]), borshBytes("new")...), gasCoin: f.gas[:],
		mutable: refAt(single, 1), objects: [][]byte{objectBody(single, owner, 1, 10, borshBytes("old"))}}

	for _, tc := range []struct {
		name   string   // name says what is wrong with the wrapper
		tx     rigTx    // tx carries the wrapper under test
		honest [][]byte // honest is what the wrapper should have carried
	}{
		{"replicated object left out", split, [][]byte{f.body}},
		{"singleton attached as replicated", relabelled, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var refused, committed [2]string

			for i, holds := range []bool{true, false} {
				rig := f.rig(t, holds)
				rig.store(objectBody(single, owner, 1, 0, borshBytes("old")))

				verdict := rig.commit(t, rig.sign(tc.tx))
				if verdict.Reason != FailAuth {
					t.Fatalf("holder=%v: want the wrapper refused, got %+v", holds, verdict)
				}
				refused[i] = f.describe(t, rig, verdict, single)

				honest := tc.tx
				honest.objects = tc.honest
				committed[i] = f.describe(t, rig, rig.commit(t, rig.sign(honest)), single)
			}

			if refused[0] != refused[1] || committed[0] != committed[1] {
				t.Fatalf("the nodes disagree:\nholder %s, then %s\nother  %s, then %s", refused[0], committed[0], refused[1], committed[1])
			}
		})
	}
}

// describe sums up what every node must agree on after a commit: the verdict, the
// tracked objects, the coins and the content of a singleton.
func (f attachedFixture) describe(t *testing.T, rig *commitRig, verdict CommittedTx, single Hash) string {
	t.Helper()

	tracker := rig.dag.tracker
	content := types.GetRootAsObject(rig.st.GetObject(single), 0).ContentBytes()

	return fmt.Sprintf("success=%v reason=%v objects=%d versions=%d/%d/%d coin=%d gas=%d pooled=%d singleton=%q",
		verdict.Success, verdict.Reason, len(tracker.Export()),
		tracker.getVersion(f.target), tracker.getVersion(f.coin), tracker.getVersion(single),
		rigBalance(t, rig, f.coin), rigBalance(t, rig, f.gas), rig.pooled, content)
}

// TestAttachedObjects_LeftOutOfAnyCall names a replicated object without attaching
// it, in every kind of call and at every position. Only its holders could hand it to
// the pod: merging [coin, other coin, object] would fail there and move the money
// everywhere else. Every node must refuse the wrapper and write nothing at all.
func TestAttachedObjects_LeftOutOfAnyCall(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	second := Hash{0xA6}
	coins := append(refAt(f.coin, 1), refAt(second, 1)...)
	object := refAt(f.target, 1)
	amount := binary.LittleEndian.AppendUint64(nil, 5000)
	overwrite := func(id Hash) []byte { return append(bytes.Clone(id[:]), borshBytes("after")...) }

	for name, tx := range map[string]rigTx{
		"merge, object last":           {fn: "merge", mutable: slices.Concat(coins, object)},
		"merge, object first":          {fn: "merge", mutable: slices.Concat(object, coins)},
		"merge into a coin":            {fn: "merge", mutable: slices.Concat(coins[:1], object)},
		"merge, object only read":      {fn: "merge", mutable: coins, read: object},
		"overwrite the object":         {fn: "set_object", args: overwrite(f.target), mutable: object},
		"overwrite a coin beside it":   {fn: "set_object", args: overwrite(f.coin), mutable: slices.Concat(object, coins[:1])},
		"split, object first":          {fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, mutable: slices.Concat(object, coins[:1])},
		"split, object last":           {fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, mutable: slices.Concat(coins[:1], object)},
		"bond":                         {fn: "bond", args: amount, mutable: slices.Concat(coins[:1], object)},
		"delegate":                     {fn: "delegate", args: slices.Concat(owner[:], amount), mutable: slices.Concat(coins[:1], object)},
		"function that does not exist": {fn: "nothing", mutable: slices.Concat(coins[:1], object)},
	} {
		t.Run(name, func(t *testing.T) {
			for _, holds := range []bool{true, false} {
				rig := f.rig(t, holds)
				rig.fund(second, owner, 500_000)

				tx.key, tx.gasCoin = key, f.gas[:]
				before := rig.stored(t)

				if verdict := rig.commit(t, rig.sign(tx)); verdict.Success || verdict.Reason != FailAuth {
					t.Errorf("holder=%v: want the wrapper refused, got %+v", holds, verdict)
				}
				if !maps.Equal(rig.stored(t), before) {
					t.Errorf("holder=%v: a refused wrapper changed the stored state", holds)
				}
				f.requireUntouched(t, rig, holds)
			}
		})
	}
}

// stored copies everything the node has written.
func (r *commitRig) stored(t *testing.T) map[string]string {
	t.Helper()

	entries := make(map[string]string)
	err := r.dag.tracker.db.IteratePrefix(nil, func(key, value []byte) error {
		entries[string(key)] = string(value)
		return nil
	})
	if err != nil {
		t.Fatalf("read the store: %v", err)
	}
	if len(entries) == 0 {
		t.Fatal("the store reads empty, the comparison would prove nothing")
	}

	return entries
}
