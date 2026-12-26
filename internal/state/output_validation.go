package state

import (
	"fmt"
	"slices"

	"BluePods/internal/types"
)

const (
	// parentKindKeyRoot marks a created object's parent bytes as an Ed25519
	// public key: the object roots directly at a key.
	parentKindKeyRoot byte = 0

	// parentKindObject marks a created object's parent bytes as another object's
	// 32-byte ID: the object hangs under a parent object.
	parentKindObject byte = 1
)

// validateOutput enforces every pod-output invariant before any mutation is
// applied: creation limits, the domain-registration rejection, the size of every
// content, the creation-permission rule, what a pod may create and update, the conservation of
// coins, and the pod-output deletion carve-out. The first failing check reverts
// the whole output (fees stay kept by the caller).
func (s *State) validateOutput(output *types.PodExecuteOutput, tx *types.Transaction, txHash Hash, inputs []*types.Object) error {
	if err := validateCreationLimits(output, tx); err != nil {
		return err
	}

	if err := validateDomainRegistrations(output); err != nil {
		return err
	}

	if err := validateContentSizes(output); err != nil {
		return err
	}

	if err := s.validateCreatedParents(output, tx, txHash); err != nil {
		return err
	}

	if err := s.validateCreatedKinds(output, tx); err != nil {
		return err
	}

	if err := s.validateUpdatedObjects(output, tx, inputs); err != nil {
		return err
	}

	if err := s.validateCoinsConserved(output, tx, inputs); err != nil {
		return err
	}

	return validateOutputDeletions(output, tx, inputs)
}

// validateCreationLimits rejects an output that creates more objects than the
// transaction header permits. max_create_domains is deprecated and no longer
// bounds anything here: validateDomainRegistrations rejects any registered
// domain unconditionally, regardless of what the header declares.
func validateCreationLimits(output *types.PodExecuteOutput, tx *types.Transaction) error {
	if output.CreatedObjectsLength() > tx.CreatedObjectsReplicationLength() {
		return fmt.Errorf("created %d objects, max allowed %d", output.CreatedObjectsLength(), tx.CreatedObjectsReplicationLength())
	}

	return nil
}

// validateDomainRegistrations rejects a pod output that declares any
// registered domain at all. The pod domain write path is retired: domain
// registration is a declared operation now (internal/consensus), applied
// deterministically at commit and visible to every node without execution, so
// a pod output can no longer be the channel that binds a name. This is
// unconditional — well-formedness, collision, and the max_create_domains
// count no longer matter, since no count of pod-declared domains is ever
// valid.
func validateDomainRegistrations(output *types.PodExecuteOutput) error {
	if output.RegisteredDomainsLength() > 0 {
		return fmt.Errorf("pod output declares %d registered domain(s): the pod domain write path is retired, use a declared domain operation", output.RegisteredDomainsLength())
	}

	return nil
}

// validateCreatedParents enforces the creation-permission rule: a created
// object rooted at a key may root at any key (a gift, paid for by the
// creator), while a created object hung under another object must be an
// object the sender controls, an object this transaction reaches through a
// domain reference, or an object created earlier in this same output.
// Same-output parents are staged in output order so a nested creation (B under
// a just-created A) is authorized before the tracker has learned A.
//
// An object the transaction deletes is no parent for anyone: its deletion settles
// right after the pod, and a child left under it would answer to nobody. A
// transaction that creates runs on every node, so they all refuse it alike.
func (s *State) validateCreatedParents(output *types.PodExecuteOutput, tx *types.Transaction, txHash Hash) error {
	sender := extractSender(tx)
	deleted := deletedRefs(tx)
	domainParents := s.domainReferencedParents(tx)
	staged := make(map[Hash]bool, output.CreatedObjectsLength())

	var obj types.Object
	for i := 0; i < output.CreatedObjectsLength(); i++ {
		if !output.CreatedObjects(&obj, i) {
			continue
		}

		if obj.ParentKind() != parentKindKeyRoot && slices.Contains(deleted, objectOwner(&obj)) {
			return fmt.Errorf("created object %d hangs under an object this transaction deletes", i)
		}

		if !s.createdParentAllowed(obj.ParentKind(), objectOwner(&obj), sender, staged, domainParents, tx) {
			return fmt.Errorf("created object %d declares an unauthorized parent", i)
		}

		staged[computeObjectID(txHash, uint32(i))] = true
	}

	return nil
}

// createdParentAllowed reports whether a created object's declared parent
// satisfies the creation-permission rule. A KeyRoot parent may be any key: the
// creator pays the deposit, so rooting a new object at someone else's key is a
// gift, the same consent-free attach the transfer operation already allows.
// The protected surface is the object-parent branches: an object-parent is
// allowed only when it was created earlier in this output, is reached through
// a domain reference, or is controlled by the sender per the consensus cascade
// walk. Any other parent kind is refused: the tracker would not count the object
// as a child, and its parent could be deleted from under it.
func (s *State) createdParentAllowed(kind byte, parent, sender Hash, staged, domainParents map[Hash]bool, tx *types.Transaction) bool {
	if kind == parentKindKeyRoot {
		return true
	}

	if kind != parentKindObject {
		return false
	}

	if staged[parent] || domainParents[parent] {
		return true
	}

	return s.parentValidator != nil && s.parentValidator(kind, parent, sender, tx)
}

// domainReferencedParents resolves the object IDs this transaction reaches
// through a mutable domain reference, mirroring the shared-access ownership
// exemption the commit path already grants domain refs. A created object may
// hang under any of these shared, domain-named objects.
func (s *State) domainReferencedParents(tx *types.Transaction) map[Hash]bool {
	parents := make(map[Hash]bool)

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		name := ref.Domain()
		if len(name) == 0 {
			continue
		}

		// ResolveDomain, not a raw leaf read: an expired name resolves to
		// nothing, so it grants no shared-access exemption either.
		if id, ok := s.ResolveDomain(string(name)); ok {
			parents[id] = true
		}
	}

	return parents
}

// validateOutputDeletions rejects a pod output that deletes objects unless the
// transaction is globally executed, so the deletion is applied uniformly on
// every node. Global execution holds when the transaction creates objects, or
// when every mutable reference is a singleton (the merge carve-out); a
// sharded deletion in any other transaction is rejected. This condition
// mirrors the commit-path global-execution guard at internal/consensus/commit.go
// (the CreatedObjectsReplicationLength skip check) and must evolve alongside
// it: a term added or removed there needs the matching term added or removed
// here. max_create_domains used to widen this the same way — a pod-driven
// domain registration also ran on every node — but that write path is
// retired, and validateDomainRegistrations rejects any registered_domains
// before this check ever runs, so max_create_domains no longer belongs here.
func validateOutputDeletions(output *types.PodExecuteOutput, tx *types.Transaction, inputs []*types.Object) error {
	if output.DeletedObjectsLength() == 0 {
		return nil
	}

	if tx.CreatedObjectsReplicationLength() > 0 || allMutableRefsSingletons(tx, inputs) {
		return nil
	}

	return fmt.Errorf("pod output deletes objects in a transaction that is not globally executed")
}

// allMutableRefsSingletons reports whether every mutable reference resolves to a
// singleton, which is the network-uniform proxy for "every node executes this
// transaction": all validators hold every singleton. A reference not carried in
// the inputs defaults to a singleton, matching the commit-path holder check; a
// domain reference, whose target replication is not proven here, is treated as
// non-singleton.
func allMutableRefsSingletons(tx *types.Transaction, inputs []*types.Object) bool {
	replication := replicationByID(inputs)

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		idBytes := ref.IdBytes()
		if len(idBytes) != 32 {
			return false
		}

		var id Hash
		copy(id[:], idBytes)

		if replication[id] > 0 {
			return false
		}
	}

	return true
}

// inputsByID indexes the attested input objects by their 32-byte ID.
func inputsByID(inputs []*types.Object) map[Hash]*types.Object {
	byID := make(map[Hash]*types.Object, len(inputs))

	for _, obj := range inputs {
		if obj == nil {
			continue
		}

		byID[objectIDOf(obj)] = obj
	}

	return byID
}

// replicationByID indexes each attested input object's replication by its ID.
func replicationByID(inputs []*types.Object) map[Hash]uint16 {
	replication := make(map[Hash]uint16, len(inputs))

	for _, obj := range inputs {
		if obj == nil {
			continue
		}

		replication[objectIDOf(obj)] = obj.Replication()
	}

	return replication
}

// objectIDOf copies an object's 32-byte ID into a Hash, or the zero hash when it
// is absent or malformed.
func objectIDOf(obj *types.Object) Hash {
	var id Hash
	if b := obj.IdBytes(); len(b) == 32 {
		copy(id[:], b)
	}

	return id
}

// objectOwner copies an object's 32-byte owner (its parent bytes) into a Hash,
// or the zero hash when it is absent or malformed.
func objectOwner(obj *types.Object) Hash {
	var owner Hash
	if b := obj.OwnerBytes(); len(b) == 32 {
		copy(owner[:], b)
	}

	return owner
}
