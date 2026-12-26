package main

import (
	"testing"

	"BluePods/internal/network"
	"BluePods/internal/types"
)

// TestHandleGetObject_GivesOnlyACurrentCopy checks what a node answers from its own copy of
// a replicated object, to a client and to another node alike, by how that copy stands
// against the committed version. Holding the object now, or before, changes nothing.
func TestHandleGetObject_GivesOnlyACurrentCopy(t *testing.T) {
	h := newHandover(t)
	deleted := h.objects(t, 2)[1]

	for name, tc := range map[string]struct {
		id      [32]byte // id is the object read
		version uint64   // version is the version of the node's copy
		found   bool     // found is whether the node gives it
	}{
		"behind":  {h.object, movedVersion - 1, false},
		"current": {h.object, movedVersion, true},
		"ahead":   {h.object, movedVersion + 1, true},
		"deleted": {deleted, movedVersion, false},
	} {
		for holder, n := range map[string]*Node{"a holder": h.after[0], "a former holder": h.before} {
			storeReplicatedObject(n.state, tc.id, trueOwner, tc.version, movedReplication)

			for _, localOnly := range []bool{true, false} {
				data, err := n.handleGetObject(network.EncodeGetObject(&network.GetObjectRequest{ObjectID: tc.id, LocalOnly: localOnly}))
				if err != nil {
					t.Fatalf("read: %v", err)
				}

				if got := objectIn(data); (got != nil) != tc.found {
					t.Errorf("%s, %s, local only %v: found = %v, want %v", name, holder, localOnly, got != nil, tc.found)
				}
			}
			n.state.DeleteObject(tc.id)
		}
	}
}

// TestHandleGetObject_WhileHoldersChange checks an object stays readable through any node
// while those that hold it now wait for their copy: the former holder still has it.
func TestHandleGetObject_WhileHoldersChange(t *testing.T) {
	h := newHandover(t)
	storeReplicatedObject(h.before.state, h.object, trueOwner, movedVersion, movedReplication)

	// One of them has an old copy, which must not hide the current one.
	storeReplicatedObject(h.after[1].state, h.object, oldOwner, movedVersion-1, movedReplication)

	for i, n := range h.after {
		resp := routedGetObject(t, n, h.object)
		if !resp.Found {
			t.Fatalf("holder %d: object not found", i)
		}
		if got := types.GetRootAsObject(resp.Data, 0); got.Version() != movedVersion || [32]byte(got.OwnerBytes()) != trueOwner {
			t.Errorf("holder %d: gave version %d owned by %x", i, got.Version(), got.OwnerBytes()[:1])
		}
	}
}

// TestFetchObjectFromHolder_JudgesTheAnswer checks a read never passes on what another node
// should not have given, and still finds an object this node does not know of yet.
func TestFetchObjectFromHolder_JudgesTheAnswer(t *testing.T) {
	h := newHandover(t)
	n, source, unknown := h.after[0], newFetchTestNode(t), h.objects(t, 2)[1]

	for name, tc := range map[string]struct {
		asked, given [32]byte // asked and given are the object read and the one answered
		version      uint64   // version is the version answered
		found        bool     // found is whether the reader gets it
	}{
		"behind":               {h.object, h.object, movedVersion - 1, false},
		"current":              {h.object, h.object, movedVersion, true},
		"ahead":                {h.object, h.object, movedVersion + 1, true},
		"another object":       {h.object, unknown, movedVersion, false},
		"unknown to this node": {unknown, unknown, movedVersion, true},
		"another, for unknown": {unknown, h.object, movedVersion, false},
	} {
		storeReplicatedObject(source.state, tc.given, trueOwner, tc.version, movedReplication)
		data := source.state.GetObject(tc.given)
		answer(h.after[1], func([32]byte) ([]byte, error) { return data, nil })

		if got := n.fetchObjectFromHolder(tc.asked); (got != nil) != tc.found {
			t.Errorf("%s: found = %v, want %v", name, got != nil, tc.found)
		}
	}
}
