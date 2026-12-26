package consensus

import (
	"maps"
	"testing"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// requireSameEntries fails unless every node stores the same tracking entries, byte for
// byte.
func requireSameEntries(t *testing.T, nodes ...*commitRig) {
	t.Helper()

	want := nodes[0].family(t, trackerKeyPrefix)
	for _, node := range nodes[1:] {
		if got := node.family(t, trackerKeyPrefix); !maps.Equal(got, want) {
			t.Fatalf("the nodes track different things:\n%x\n%x", want, got)
		}
	}
}

// contentHash reads what the node tracks of an object's content.
func (r *commitRig) contentHash(id Hash) Hash {
	entry, _ := r.dag.tracker.get(id)

	return entry.contentHash
}

// overwritten is the content hash an overwriteArgs call leaves.
func overwritten() Hash {
	return attest.ContentHash(types.ObjectKindObject, borshBytes("after"))
}

// contentPair is a node that holds every replicated object and one that holds none.
type contentPair struct {
	holder, stranger *commitRig
}

// commit runs one transaction on both nodes and checks they track the same afterwards.
// The bodies of the objects named as mutable are attached, as the holder stores them.
func (p contentPair) commit(t *testing.T, spec rigTx, want FailReason, mutable ...Hash) []byte {
	t.Helper()

	for _, id := range mutable {
		spec.mutable = append(spec.mutable, refAt(id, p.holder.dag.tracker.getVersion(id))...)
		spec.objects = append(spec.objects, p.holder.st.GetObject(id))
	}

	atx := p.holder.sign(spec)
	for _, node := range []*commitRig{p.holder, p.stranger} {
		if verdict := node.commit(t, atx); verdict.Reason != want {
			t.Fatalf("got %+v, want reason %v", verdict, want)
		}
	}
	requireSameEntries(t, p.holder, p.stranger)

	return atx
}

// create commits the creation of a replicated object on both nodes.
func (p contentPair) create(t *testing.T, spec rigTx, owner Hash, content string) Hash {
	t.Helper()

	spec.fn, spec.args, spec.reps = "create_object", createArgs(owner, 3, content), []uint16{3}
	atx := p.commit(t, spec, FailNone)

	return types.CreatedObjectID([32]byte(types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil).HashBytes()), 0)
}

// requireHeld fails unless what both nodes track of an object is the hash of the body
// the holder stores.
func (p contentPair) requireHeld(t *testing.T, id Hash) {
	t.Helper()

	want := trackedContentHash(p.holder.st.GetObject(id))
	if got := p.stranger.contentHash(id); got != want {
		t.Fatalf("object %x: tracked as %x, its holder stores %x", id[:4], got[:4], want[:4])
	}
	if p.stranger.st.GetObject(id) != nil {
		t.Fatal("the other node holds the body: it proves nothing")
	}
}

// TestContentHashOutlivesATransfer creates two objects and moves them around with
// operations and refusals, none of which touches a content. Both nodes must go on
// knowing what the holder stores.
func TestContentHashOutlivesATransfer(t *testing.T) {
	key, owner := newAccount(t)
	heirKey, heir := newAccount(t)
	gas, heirGas := Hash{0xF1}, Hash{0xF2}

	pair := contentPair{newCommitRig(t, true), newCommitRig(t, false)}
	for _, node := range []*commitRig{pair.holder, pair.stranger} {
		node.fund(gas, owner, 1_000_000)
		node.fund(heirGas, heir, 1_000_000)
	}

	byOwner, byHeir := rigTx{key: key, gasCoin: gas[:]}, rigTx{key: heirKey, gasCoin: heirGas[:]}
	first, second := pair.create(t, byOwner, owner, "first"), pair.create(t, byOwner, owner, "second")
	pair.requireHeld(t, first)
	pair.requireHeld(t, second)

	under := genesis.DeclaredOp{Kind: reparentOp, ObjectID: second[:], TargetKind: objectParentKind, Target: first[:]}

	for _, step := range []struct {
		name   string               // name says what is sent
		tx     rigTx                // tx is who sends it, with a call when there is one
		ops    []genesis.DeclaredOp // ops are the declared operations
		object Hash                 // object is the one named as mutable
		want   FailReason           // want is the expected verdict
	}{
		{"a transfer", byOwner, []genesis.DeclaredOp{reparentTo(first, heir)}, first, FailNone},
		{"the way back", byHeir, []genesis.DeclaredOp{reparentTo(first, owner)}, first, FailNone},
		{"a child gained", byOwner, []genesis.DeclaredOp{under}, second, FailNone},
		{"a child lost", byOwner, []genesis.DeclaredOp{reparentTo(second, owner)}, second, FailNone},
		{"a refused call", rigTx{key: heirKey, gasCoin: heirGas[:], fn: "set_object", args: overwriteArgs(first)}, nil, first, FailOwner},
		{"a refused list", byOwner, []genesis.DeclaredOp{reparentTo(first, heir), reparentTo(gas, heir)}, first, FailOps},
	} {
		t.Log(step.name)
		step.tx.ops = step.ops
		pair.commit(t, step.tx, step.want, step.object)
		pair.requireHeld(t, first)
		pair.requireHeld(t, second)
	}
}

// TestContentHashFollowsAPodEveryoneRuns commits a call on a singleton and two
// replicated objects, of which the pod returns one. Every node learns its new content,
// and keeps what it knew of the other. One of the nodes still stores an old body of the
// object, as a node that no longer holds it does. When the pod fails nothing changes.
func TestContentHashFollowsAPodEveryoneRuns(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	for fn, want := range map[string]Hash{"set_object": overwritten(), "nothing": trackedContentHash(f.body)} {
		t.Run(fn, func(t *testing.T) {
			former := f.rig(t, false)
			former.st.SetObject(replicatedBody(f.target, owner, 0, borshBytes("old")))
			nodes := []*commitRig{f.rig(t, true), f.rig(t, false), former}

			atx := nodes[0].sign(rigTx{key: key, fn: fn, args: overwriteArgs(f.target), gasCoin: f.gas[:],
				mutable: append(append(refAt(f.target, 1), refAt(f.other, 1)...), refAt(f.coin, 1)...),
				objects: [][]byte{f.body, f.otherBody}})

			for i, node := range nodes {
				if verdict := node.commit(t, atx); verdict.Success != (fn == "set_object") {
					t.Fatalf("node %d: %+v", i, verdict)
				}
				if got := node.contentHash(f.target); got != want {
					t.Errorf("node %d: the object is tracked as %x, want %x", i, got[:4], want[:4])
				}
				if node.contentHash(f.other) != trackedContentHash(f.otherBody) {
					t.Errorf("node %d: the object the pod did not return changed", i)
				}
				if got := node.family(t, trackerKeyPrefix)[string(node.dag.tracker.makeKey(f.coin))]; len(got) != trackedSize {
					t.Errorf("node %d: the coin has an entry of %d bytes", i, len(got))
				}
			}
			requireSameEntries(t, nodes...)
		})
	}
}

// TestContentHashUnknownWhileEntrusted commits calls that only holders run. A node that
// did not run one cannot tell a failure from a change, so nobody may claim to know the
// content of the objects it names as mutable. One only read keeps its hash, and the
// next call every node runs gives the others one again.
func TestContentHashUnknownWhileEntrusted(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)
	kept := trackedContentHash(f.otherBody)

	both := rigTx{key: key, args: overwriteArgs(f.target), gasCoin: f.gas[:],
		mutable: append(refAt(f.target, 1), refAt(f.other, 1)...), objects: [][]byte{f.body, f.otherBody}}
	reading := both
	reading.mutable, reading.read = refAt(f.target, 1), refAt(f.other, 1)

	for name, tc := range map[string]struct {
		tx    rigTx  // tx is the call, without its function
		fn    string // fn is the function
		other Hash   // other is what must be tracked of the second object
	}{
		"success":                {both, "set_object", Hash{}},
		"failure":                {both, "nothing", Hash{}},
		"success, one only read": {reading, "set_object", kept},
	} {
		t.Run(name, func(t *testing.T) {
			tc.tx.fn = tc.fn
			nodes := []*commitRig{f.rig(t, true), f.rig(t, false)}
			atx := nodes[0].sign(tc.tx)

			for i, node := range nodes {
				if verdict := node.commit(t, atx); verdict.Success != (tc.fn == "set_object" || i > 0) {
					t.Fatalf("node %d: %+v", i, verdict)
				}
				if got := node.contentHash(f.target); got != (Hash{}) {
					t.Errorf("node %d claims to know the content: %x", i, got[:4])
				}
				if got := node.contentHash(f.other); got != tc.other {
					t.Errorf("node %d tracks the second object as %x, want %x", i, got[:4], tc.other[:4])
				}
			}
			requireSameEntries(t, nodes...)

			f.requireKnownAgain(t, tc.tx, nodes)
		})
	}
}

// requireKnownAgain commits a call every node runs on the object of an entrusted call,
// and checks they all know its content afterwards.
func (f attachedFixture) requireKnownAgain(t *testing.T, tx rigTx, nodes []*commitRig) {
	t.Helper()

	tx.fn, tx.read = "set_object", nil
	tx.mutable = append(refAt(f.target, 2), refAt(f.coin, 1)...)
	tx.objects = [][]byte{nodes[0].st.GetObject(f.target)}
	atx := nodes[0].sign(tx)

	for i, node := range nodes {
		if verdict := node.commit(t, atx); !verdict.Success {
			t.Fatalf("node %d: %+v", i, verdict)
		}
		if got := node.contentHash(f.target); got != overwritten() {
			t.Errorf("node %d: tracked as %x after a call every node runs", i, got[:4])
		}
	}
	requireSameEntries(t, nodes...)
}
