package state

import (
	"bytes"
	"encoding/binary"

	"BluePods/internal/types"
	"BluePods/internal/validators"
)

// delegationContentSize is the serialized length of a delegation position's
// content: validator pubkey (32) followed by the delegated amount (8 LE). It
// mirrors the consensus codec layout.
const delegationContentSize = 32 + 8

// consensusKeyPrefixes are the storage prefixes that hold non-object data and
// must be skipped when scanning for delegation-position objects. Objects use a
// bare 32-byte key, so a key is an object candidate only when it is 32 bytes
// long and carries none of these prefixes.
var consensusKeyPrefixes = [][]byte{
	[]byte("v:"), []byte("r:"), []byte("m:"), []byte("t:"), []byte("d:"), []byte("objsig:"),
}

// Delegations returns every delegation position, grouped by the validator it
// targets. It scans the object store once, in key order, so each group is in the
// same order on every node. It satisfies the consensus DelegationEnumerator contract
// used by the epoch-boundary reward split.
// TODO: index per validator when delegation count grows.
func (s *State) Delegations() map[validators.Hash][]validators.Delegation {
	groups := make(map[validators.Hash][]validators.Delegation)

	_ = s.db.Iterate(func(key, value []byte) error {
		if !isObjectKey(key) {
			return nil
		}

		if validator, position, ok := decodeDelegationPosition(value); ok {
			groups[validator] = append(groups[validator], position)
		}

		return nil
	})

	return groups
}

// isObjectKey reports whether a storage key addresses an object (a bare 32-byte
// key with no consensus-data prefix).
func isObjectKey(key []byte) bool {
	if len(key) != 32 {
		return false
	}

	for _, prefix := range consensusKeyPrefixes {
		if bytes.HasPrefix(key, prefix) {
			return false
		}
	}

	return true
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
