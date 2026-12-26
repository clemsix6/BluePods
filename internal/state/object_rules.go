package state

import (
	"bytes"
	"fmt"

	"BluePods/internal/types"
)

// validateContentSizes checks that no object a pod creates or changes holds more than
// an object may. The deposit is the same for every size, so a larger one would be
// stored by its holders without being paid for.
func validateContentSizes(output *types.PodExecuteOutput) error {
	if err := checkContentSizes(output.CreatedObjectsLength(), output.CreatedObjects); err != nil {
		return fmt.Errorf("created object:\n%w", err)
	}

	if err := checkContentSizes(output.UpdatedObjectsLength(), output.UpdatedObjects); err != nil {
		return fmt.Errorf("updated object:\n%w", err)
	}

	return nil
}

// checkContentSizes checks the content of every object in one of a pod output's
// vectors.
func checkContentSizes(count int, at func(obj *types.Object, i int) bool) error {
	var obj types.Object
	for i := 0; i < count; i++ {
		if !at(&obj, i) {
			continue
		}

		if size := obj.ContentLength(); size > types.MaxObjectContent {
			return fmt.Errorf("object %d holds %d bytes, at most %d allowed", i, size, types.MaxObjectContent)
		}
	}

	return nil
}

// validateCreatedKinds checks what a pod creates. Each object is replicated as the
// transaction declared, because that is what its deposit was paid for. A plain
// object is anyone's to create, a coin only the system pod's, and a delegation
// position no pod's: the protocol writes those itself.
func (s *State) validateCreatedKinds(output *types.PodExecuteOutput, tx *types.Transaction) error {
	fromSystemPod := s.systemPod != Hash{} && extractPodID(tx) == s.systemPod

	var obj types.Object
	for i := 0; i < output.CreatedObjectsLength(); i++ {
		if !output.CreatedObjects(&obj, i) {
			continue
		}

		if got, want := obj.Replication(), tx.CreatedObjectsReplication(i); got != want {
			return fmt.Errorf("created object %d has replication %d, the transaction declared %d", i, got, want)
		}

		if obj.Kind() == types.ObjectKindObject {
			continue
		}

		if obj.Kind() != types.ObjectKindCoin || !fromSystemPod {
			return fmt.Errorf("created object %d has kind %s, which this pod cannot create", i, obj.Kind())
		}
	}

	return nil
}

// validateUpdatedObjects checks what a pod changes. It may only change an object
// the transaction references mutably by ID, since those are the references whose
// ownership is checked, and only once. A domain name is public and proves nothing
// about who calls, so it opens no object to changes. The object keeps its parent
// and its kind, and a delegation position is out of every pod's reach.
func (s *State) validateUpdatedObjects(output *types.PodExecuteOutput, tx *types.Transaction, inputs []*types.Object) error {
	byID := inputsByID(inputs)
	refs := mutableRefIDs(tx)
	seen := make(map[Hash]bool, len(refs))

	var obj types.Object
	for i := 0; i < output.UpdatedObjectsLength(); i++ {
		if !output.UpdatedObjects(&obj, i) {
			continue
		}

		id := objectIDOf(&obj)
		if !refs[id] {
			return fmt.Errorf("updated object %d is not a mutable reference of the transaction", i)
		}

		if seen[id] {
			return fmt.Errorf("updated object %d appears twice", i)
		}
		seen[id] = true

		base := s.currentObject(id, byID)
		if base == nil {
			return fmt.Errorf("updated object %d has no current copy", i)
		}

		if err := checkIdentityKept(&obj, base); err != nil {
			return fmt.Errorf("updated object %d:\n%w", i, err)
		}
	}

	return nil
}

// checkIdentityKept checks that an update leaves an object what it was and where
// it was. Reparenting and transfers go through declared operations at commit,
// never through a pod.
func checkIdentityKept(updated, base *types.Object) error {
	if updated.ParentKind() != base.ParentKind() || !bytes.Equal(updated.OwnerBytes(), base.OwnerBytes()) {
		return fmt.Errorf("changed its parent")
	}

	if updated.Kind() != base.Kind() {
		return fmt.Errorf("changed its kind from %s to %s", base.Kind(), updated.Kind())
	}

	if base.Kind() == types.ObjectKindDelegation {
		return fmt.Errorf("a delegation position is not a pod's to change")
	}

	return nil
}

// validateCoinsConserved checks that the coins hold as much after the execution as
// before. Whatever a pod computes, it moves balances and never makes or loses one.
func (s *State) validateCoinsConserved(output *types.PodExecuteOutput, tx *types.Transaction, inputs []*types.Object) error {
	byID := inputsByID(inputs)
	left := make(map[Hash]uint64)
	var before, after uint64

	var obj types.Object
	for i := 0; i < output.UpdatedObjectsLength(); i++ {
		if !output.UpdatedObjects(&obj, i) || obj.Kind() != types.ObjectKindCoin {
			continue
		}

		id := objectIDOf(&obj)
		if err := addBalance(&before, s.currentObject(id, byID)); err != nil {
			return fmt.Errorf("coin %d before execution:\n%w", i, err)
		}

		balance, err := types.CoinBalance(&obj)
		if err != nil {
			return fmt.Errorf("updated coin %d:\n%w", i, err)
		}

		left[id] = balance
		if err := addBalance(&after, &obj); err != nil {
			return fmt.Errorf("updated coin %d:\n%w", i, err)
		}
	}

	for i := 0; i < output.CreatedObjectsLength(); i++ {
		if !output.CreatedObjects(&obj, i) || obj.Kind() != types.ObjectKindCoin {
			continue
		}

		if err := addBalance(&after, &obj); err != nil {
			return fmt.Errorf("created coin %d:\n%w", i, err)
		}
	}

	if before != after {
		return fmt.Errorf("coins held %d before execution and %d after", before, after)
	}

	return s.validateDeletedValue(tx, left)
}

// addBalance adds a coin's balance to total, refusing anything that is not a coin
// and a sum no supply could back.
func addBalance(total *uint64, coin *types.Object) error {
	balance, err := types.CoinBalance(coin)
	if err != nil {
		return err
	}

	sum := *total + balance
	if sum < *total {
		return fmt.Errorf("balances overflow")
	}

	*total = sum

	return nil
}

// validateDeletedValue checks that what the transaction deletes is worth nothing:
// a coin goes only once empty, and a delegation position only through undelegate.
// The coin paying for the transaction stays, because refunds are credited to it.
// left holds the balance each updated coin ends the execution with.
func (s *State) validateDeletedValue(tx *types.Transaction, left map[Hash]uint64) error {
	for _, id := range deletedRefs(tx) {
		data := s.objects.get(id)
		if data == nil {
			continue
		}

		obj := types.GetRootAsObject(data, 0)

		switch obj.Kind() {
		case types.ObjectKindObject:
			continue
		case types.ObjectKindCoin:
		default:
			return fmt.Errorf("deleted object %x has kind %s", id[:4], obj.Kind())
		}

		balance, updated := left[id]
		if !updated {
			balance, _ = types.CoinBalance(obj)
		}

		if balance > 0 || bytes.Equal(tx.GasCoinBytes(), id[:]) {
			return fmt.Errorf("deleted coin %x still backs value", id[:4])
		}
	}

	return nil
}

// currentObject returns the copy an update builds on, the same on every node. A
// singleton is read from local state, which every node holds, so a copy attached
// to the transaction can never stand in for it. A replicated object is the
// attested copy its holders signed.
func (s *State) currentObject(id Hash, inputs map[Hash]*types.Object) *types.Object {
	if data := s.objects.get(id); data != nil {
		if stored := types.GetRootAsObject(data, 0); stored.Replication() == 0 {
			return stored
		}
	}

	if input := inputs[id]; input != nil && input.Replication() > 0 {
		return input
	}

	return nil
}

// mutableRefIDs returns the IDs a transaction references mutably. A domain
// reference carries none.
func mutableRefIDs(tx *types.Transaction) map[Hash]bool {
	ids := make(map[Hash]bool, tx.MutableRefsLength())

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		if b := ref.IdBytes(); len(b) == 32 {
			ids[Hash(b)] = true
		}
	}

	return ids
}

// deletedRefs returns the objects a transaction deletes: those it both declares
// deleted and references mutably, the very set consensus settles deposits for.
// Reading the declared list alone would let a holder drop an object the other
// nodes keep.
func deletedRefs(tx *types.Transaction) []Hash {
	refs := mutableRefIDs(tx)
	data := tx.DeletedObjectsBytes()

	var ids []Hash
	for ; len(data) >= len(Hash{}); data = data[len(Hash{}):] {
		id := Hash(data[:len(Hash{})])
		if refs[id] {
			delete(refs, id) // once per object
			ids = append(ids, id)
		}
	}

	return ids
}
