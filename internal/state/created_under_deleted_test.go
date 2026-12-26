package state

import (
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// TestValidateOutput_CreateUnderDeletedObjectReverts checks that a pod cannot hang a
// new object under one its transaction deletes. The deletion settles once the pod has
// run, so the child would be left under a parent nobody can control again. An object
// declared deleted but not referenced mutably stays, so it can still be a parent.
func TestValidateOutput_CreateUnderDeletedObjectReverts(t *testing.T) {
	sender, doomed, kept, unreferenced := Hash{0x01}, Hash{0x50}, Hash{0x51}, Hash{0x52}

	s := New(newTestStorage(t), nil)
	s.SetParentValidator(func(byte, [32]byte, [32]byte, *types.Transaction) bool { return true })

	body := genesis.BuildUnsignedTxBytesSponsored(sender[:], rulesPod, "f", nil, []uint16{0}, 0, nil,
		refsTo(doomed), nil, genesis.Sponsorship{}, concatIDs([]Hash{doomed, unreferenced}), nil)
	tx := types.GetRootAsTransaction(body, 0)

	for parent, want := range map[Hash]bool{doomed: false, kept: true, unreferenced: true} {
		output := buildCreatedParentsOutput([]createdSpec{{owner: parent, parentKind: parentKindObject}})
		err := s.validateOutput(types.GetRootAsPodExecuteOutput(output, 0), tx, Hash{}, nil)
		if got := err == nil; got != want {
			t.Errorf("child under %x: accepted=%v, want %v (%v)", parent[:1], got, want, err)
		}
	}

	// A key is never deleted, even one that happens to spell the object's ID.
	output := buildCreatedParentsOutput([]createdSpec{{owner: doomed, parentKind: parentKindKeyRoot}})
	if err := s.validateOutput(types.GetRootAsPodExecuteOutput(output, 0), tx, Hash{}, nil); err != nil {
		t.Errorf("child under a key: %v", err)
	}
}
