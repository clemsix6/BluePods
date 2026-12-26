package consensus

import (
	"bytes"
	"testing"

	"BluePods/internal/types"
)

// lengthPrefix is what the system pod's serialization adds in front of a content.
const lengthPrefix = 4

// TestObjectSize_LimitHoldsThroughThePod creates and rewrites objects of the largest
// size and of one byte more, on a holder and through the real system pod. A refusal
// stores nothing and leaves the object usable.
func TestObjectSize_LimitHoldsThroughThePod(t *testing.T) {
	key, owner := newAccount(t)
	gas := Hash{0xD1}
	fits := bytes.Repeat([]byte{'x'}, types.MaxObjectContent-lengthPrefix)
	over := append([]byte{'x'}, fits...)

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 10_000_000)

	create := func(content []byte) rigTx {
		return rigTx{key: key, fn: "create_object", args: createObjectArgs(owner, 0, content), reps: []uint16{0}, gasCoin: gas[:]}
	}

	id := rig.created(t, create(fits))
	if got := rig.contentSize(id); got != types.MaxObjectContent {
		t.Fatalf("stored content is %d bytes, want %d", got, types.MaxObjectContent)
	}

	rig.st.SetOnObjectCreated(func([32]byte, uint64, uint16, uint64, byte, [32]byte, [32]byte) {
		t.Error("a refused creation stored an object")
	})
	if v := rig.commit(t, rig.sign(create(over))); v.Success || v.Reason != FailRevert {
		t.Fatalf("creation one byte over: %+v, want a revert", v)
	}

	set := func(content []byte) rigTx {
		return rigTx{key: key, fn: "set_object", args: setObjectArgs(id, content), gasCoin: gas[:], mutable: refAt(id, rig.bodyVersion(t, id))}
	}

	if v := rig.commit(t, rig.sign(set([]byte("small")))); !v.Success {
		t.Fatalf("rewrite with a small content: %+v", v)
	}

	small := rig.contentSize(id)
	if v := rig.commit(t, rig.sign(set(over))); v.Success || v.Reason != FailRevert {
		t.Fatalf("rewrite one byte over: %+v, want a revert", v)
	}
	if got := rig.contentSize(id); got != small {
		t.Fatalf("a refused rewrite left %d bytes, want the %d it had", got, small)
	}

	if v := rig.commit(t, rig.sign(set(fits))); !v.Success {
		t.Fatalf("rewrite at the limit, after a refusal: %+v", v)
	}
	if got := rig.contentSize(id); got != types.MaxObjectContent {
		t.Fatalf("rewritten content is %d bytes, want %d", got, types.MaxObjectContent)
	}
}

// contentSize returns the length of a stored object's content.
func (r *commitRig) contentSize(id Hash) int {
	return types.GetRootAsObject(r.st.GetObject(id), 0).ContentLength()
}
