package state

import (
	"encoding/binary"
	"reflect"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
	"BluePods/internal/validators"
)

// buildPositionObject builds a serialized delegation-position object: owner is
// the delegator, content is validator(32) || amount(8 LE).
func buildPositionObject(id, delegator, validator [32]byte, amount uint64) []byte {
	content := make([]byte, 40)
	copy(content[:32], validator[:])
	binary.LittleEndian.PutUint64(content[32:], amount)

	b := flatbuffers.NewBuilder(256)
	idVec := b.CreateByteVector(id[:])
	ownerVec := b.CreateByteVector(delegator[:])
	contentVec := b.CreateByteVector(content)
	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddVersion(b, 0)
	types.ObjectAddOwner(b, ownerVec)
	types.ObjectAddReplication(b, 0)
	types.ObjectAddContent(b, contentVec)
	types.ObjectAddKind(b, types.ObjectKindDelegation)
	types.ObjectAddFees(b, 0)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// buildPlainCoin builds a serialized coin object (8-byte balance content) so the
// enumerator must skip it (content length != 40).
func buildPlainCoin(id, owner [32]byte, balance uint64) []byte {
	content := make([]byte, 8)
	binary.LittleEndian.PutUint64(content, balance)

	b := flatbuffers.NewBuilder(256)
	idVec := b.CreateByteVector(id[:])
	ownerVec := b.CreateByteVector(owner[:])
	contentVec := b.CreateByteVector(content)
	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddVersion(b, 1)
	types.ObjectAddOwner(b, ownerVec)
	types.ObjectAddReplication(b, 0)
	types.ObjectAddContent(b, contentVec)
	types.ObjectAddKind(b, types.ObjectKindCoin)
	types.ObjectAddFees(b, 0)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// TestDelegations checks every position is listed under the validator it targets, in
// key order, and nothing else is.
func TestDelegations(t *testing.T) {
	s := New(newTestStorage(t), nil)
	first, second := validators.Hash{0xAA}, validators.Hash{0xBB}

	s.SetObject(buildPositionObject([32]byte{0x12}, [32]byte{0x03}, first, 300))
	s.SetObject(buildPositionObject([32]byte{0x10}, [32]byte{0x01}, first, 100))
	s.SetObject(buildPositionObject([32]byte{0x11}, [32]byte{0x01}, second, 500))
	s.SetObject(buildPlainCoin([32]byte{0x13}, [32]byte{0x01}, 9999))

	want := map[validators.Hash][]validators.Delegation{
		first:  {{Delegator: validators.Hash{0x01}, Amount: 100}, {Delegator: validators.Hash{0x03}, Amount: 300}},
		second: {{Delegator: validators.Hash{0x01}, Amount: 500}},
	}
	if got := s.Delegations(); !reflect.DeepEqual(got, want) {
		t.Fatalf("delegations = %v, want %v", got, want)
	}
}

// TestDelegations_Empty checks a store without a position lists none.
func TestDelegations_Empty(t *testing.T) {
	s := New(newTestStorage(t), nil)
	s.SetObject(buildPlainCoin([32]byte{0x20}, [32]byte{0x01}, 100))

	if got := s.Delegations(); len(got) != 0 {
		t.Fatalf("delegations = %v, want none", got)
	}
}

// TestDelegations_WhateverTheObjectID stores positions whose IDs begin like
// the storage keys of other data. An ID is a hash its creator can pick by
// retrying, and a position left out would lose its share of the rewards.
func TestDelegations_WhateverTheObjectID(t *testing.T) {
	s := New(newTestStorage(t), nil)
	validator := validators.Hash{0xAA}

	prefixes := []string{"v:", "r:", "m:", "t:", "d:", "c:", "o:", "vc/", "vq/", "fault/", "objsig:"}
	for i, prefix := range prefixes {
		var id [32]byte
		copy(id[:], prefix)
		s.SetObject(buildPositionObject(id, [32]byte{byte(i + 1)}, validator, 10))
	}

	if positions := s.Delegations()[validator]; len(positions) != len(prefixes) {
		t.Errorf("found %d positions, want %d", len(positions), len(prefixes))
	}
}
