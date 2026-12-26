package daemon

import (
	"fmt"

	"BluePods/internal/types"
)

// ObjectRef names an object a transaction touches, and the version it expects.
type ObjectRef struct {
	ID      [32]byte // ID is the object identifier
	Version uint64   // Version is the version the transaction declares
}

// ReplicatedRefs returns the objects of rawTx that need attestations: the replicated ones it
// reads or changes. get reads an object, and returns no bytes for one that is not found.
// Singletons, the gas coin included, are left out.
func ReplicatedRefs(rawTx []byte, get func(id [32]byte) ([]byte, error)) ([]ObjectRef, error) {
	tx := types.GetRootAsTransaction(rawTx, 0)

	candidates := collectRefs(tx)
	refs := make([]ObjectRef, 0, len(candidates))

	for _, c := range candidates {
		objData, err := get(c.ID)
		if err != nil {
			return nil, fmt.Errorf("fetch ref %x:\n%w", c.ID[:4], err)
		}
		if objData == nil {
			// Unknown object: leave it for the validator's lifecycle checks.
			continue
		}

		obj := types.GetRootAsObject(objData, 0)
		if obj.Replication() == 0 {
			continue // singleton: never attested
		}

		refs = append(refs, c)
	}

	return refs, nil
}

// collectRefs extracts the read and mutable object references from a transaction,
// keyed by 32-byte ID (domain refs without an ID are skipped here).
func collectRefs(tx *types.Transaction) []ObjectRef {
	var refs []ObjectRef
	var ref types.ObjectRef

	for i := 0; i < tx.MutableRefsLength(); i++ {
		if tx.MutableRefs(&ref, i) {
			if r, ok := refFromObjectRef(&ref); ok {
				refs = append(refs, r)
			}
		}
	}

	for i := 0; i < tx.ReadRefsLength(); i++ {
		if tx.ReadRefs(&ref, i) {
			if r, ok := refFromObjectRef(&ref); ok {
				refs = append(refs, r)
			}
		}
	}

	return refs
}

// refFromObjectRef extracts an ObjectRef from its encoded form, or false when it
// carries no 32-byte ID (a domain-only reference).
func refFromObjectRef(ref *types.ObjectRef) (ObjectRef, bool) {
	idBytes := ref.IdBytes()
	if len(idBytes) != 32 {
		return ObjectRef{}, false
	}

	var r ObjectRef
	copy(r.ID[:], idBytes)
	r.Version = ref.Version()

	return r, true
}
