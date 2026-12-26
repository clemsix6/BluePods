package state

import (
	"encoding/binary"

	"BluePods/internal/types"
	"BluePods/internal/validators"
)

// delegationContentSize is the serialized length of a delegation position's
// content: validator pubkey (32) followed by the delegated amount (8 LE). It
// mirrors the consensus codec layout.
const delegationContentSize = 32 + 8

// Delegations returns every delegation position, grouped by the validator it
// targets. It scans the object store once, in key order, so each group is in the
// same order on every node. It satisfies the consensus DelegationEnumerator contract
// used by the epoch-boundary reward split.
// TODO: index per validator when delegation count grows.
func (s *State) Delegations() map[validators.Hash][]validators.Delegation {
	groups := make(map[validators.Hash][]validators.Delegation)

	_ = IterateObjects(s.db, func(_ [32]byte, data []byte) error {
		if validator, position, ok := decodeDelegationPosition(data); ok {
			groups[validator] = append(groups[validator], position)
		}

		return nil
	})

	return groups
}

// decodeDelegationPosition decodes a delegation position from serialized object
// bytes, returning the validator it targets. ok is false for any other object, one
// shaped like a position included.
func decodeDelegationPosition(value []byte) (validator validators.Hash, position validators.Delegation, ok bool) {
	obj := types.GetRootAsObject(value, 0)

	content, owner := obj.ContentBytes(), obj.OwnerBytes()
	if obj.Kind() != types.ObjectKindDelegation || len(content) != delegationContentSize || len(owner) != 32 {
		return validator, position, false
	}

	copy(validator[:], content[:32])
	copy(position.Delegator[:], owner)
	position.Amount = binary.LittleEndian.Uint64(content[32:])

	return validator, position, true
}
