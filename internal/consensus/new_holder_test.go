package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/types"
)

// TestNewHolder_EndsLikeTheOthers commits transactions on a replicated object on a holder
// that has it, on one that has nothing yet and on one that kept an old copy. Whatever the
// transaction does to the object, the three must store the same thing.
func TestNewHolder_EndsLikeTheOthers(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	// A pod call that creates something else is executed by every node, and only then can
	// it delete a replicated object.
	beside := rigTx{fn: "create_object", args: createArgs(owner, 0, "body"), reps: []uint16{0}}
	deleting := beside
	deleting.deleted = f.target[:]

	for name, tc := range map[string]struct {
		tx      rigTx  // tx is the call, on the object alone
		success bool   // success is whether the pod succeeds
		content string // content is what is left of the object, empty for no object
	}{
		"changed":    {rigTx{fn: "set_object", args: append(bytes.Clone(f.target[:]), borshBytes("after")...)}, true, "after"},
		"left alone": {beside, true, "genuine"},
		"deleted":    {deleting, true, ""},
		"pod failed": {rigTx{fn: "nothing"}, false, "genuine"},
	} {
		for node, prepare := range map[string]func(*commitRig){
			"has it":          func(*commitRig) {},
			"has nothing":     func(rig *commitRig) { rig.st.DeleteObject(f.target) },
			"has an old copy": func(rig *commitRig) { rig.st.SetObject(replicatedBody(f.target, owner, 0, borshBytes("old"))) },
		} {
			t.Run(name+", "+node, func(t *testing.T) {
				rig := f.rig(t, true)
				prepare(rig)

				tx := tc.tx
				tx.key, tx.gasCoin, tx.mutable, tx.objects = key, f.gas[:], refAt(f.target, 1), [][]byte{f.body}
				if verdict := rig.commit(t, rig.sign(tx)); verdict.Success != tc.success {
					t.Fatalf("verdict %+v, want success = %v", verdict, tc.success)
				}

				requireBody(t, rig.st.GetObject(f.target), tc.content)
			})
		}
	}
}

// requireBody checks a node's copy of an object one transaction after its first version: its
// content, or that there is none left when content is empty.
func requireBody(t *testing.T, data []byte, content string) {
	t.Helper()

	if data == nil || content == "" {
		if (data != nil) != (content != "") {
			t.Fatalf("has a copy = %v, want %v", data != nil, content != "")
		}
		return
	}

	obj := types.GetRootAsObject(data, 0)
	if obj.Version() != 2 || !bytes.Equal(obj.ContentBytes(), borshBytes(content)) {
		t.Fatalf("copy %q at version %d, want %q at version 2", obj.ContentBytes(), obj.Version(), content)
	}
}
