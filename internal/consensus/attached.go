package consensus

import (
	"bytes"
	"fmt"

	"BluePods/internal/types"
)

// namedObject is a replicated object a transaction names, hence must attach.
type namedObject struct {
	id          Hash   // id is the object's ID
	version     uint64 // version is the version the transaction names
	replication uint16 // replication is the holder count the tracker records
}

// checkAttachedObjects verifies that a transaction carries exactly the replicated
// objects it names, in the order it names them, each at the version it names and
// each with a proof.
//
// A singleton is never attached: every node holds it and reads its own copy. A
// replicated object is known only to its holders, so every node judges and executes
// the transaction on the attached copy. One missing would be executed by the nodes
// that happen to store it and not by the others; one nobody proved, or that the
// transaction does not name, would feed the pod whatever its submitter wrote. The
// order counts because a pod addresses its objects by position: the sender signs
// the references, not the copies, so a free order would let whoever wraps the
// transaction choose which object it writes.
//
// What is replicated is read from the object tracker, which every node holds for
// every object, never from the copy itself. The caller has already verified the
// proofs, over the attached copies, and that no two references carry the same ID.
func (d *DAG) checkAttachedObjects(atx *types.AttestedTransaction, tx *types.Transaction) error {
	named := d.namedReplicatedObjects(tx)

	if atx.ObjectsLength() != len(named) || atx.ProofsLength() != len(named) {
		return fmt.Errorf("transaction names %d replicated objects, carries %d copies and %d proofs",
			len(named), atx.ObjectsLength(), atx.ProofsLength())
	}

	var obj types.Object
	var proof types.QuorumProof

	for i, want := range named {
		if !atx.Objects(&obj, i) || !atx.Proofs(&proof, i) {
			return fmt.Errorf("cannot read attached object %d", i)
		}

		if !bytes.Equal(obj.IdBytes(), want.id[:]) || obj.Version() != want.version || obj.Replication() != want.replication {
			return fmt.Errorf("attached object %d is not %x at version %d", i, want.id[:4], want.version)
		}

		if !bytes.Equal(proof.ObjectIdBytes(), want.id[:]) {
			return fmt.Errorf("proof %d is not for %x", i, want.id[:4])
		}
	}

	return nil
}

// namedReplicatedObjects lists the replicated objects a transaction names, mutable
// references first. A reference by domain name never carries an ID, so it names none.
func (d *DAG) namedReplicatedObjects(tx *types.Transaction) []namedObject {
	var named []namedObject

	add := func(ref *types.ObjectRef) {
		id, ok := mutableRefID(ref)
		if !ok {
			return
		}

		if replication := d.tracker.getReplication(id); replication > 0 {
			named = append(named, namedObject{id: id, version: ref.Version(), replication: replication})
		}
	}

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if tx.MutableRefs(&ref, i) {
			add(&ref)
		}
	}

	for i := 0; i < tx.ReadRefsLength(); i++ {
		if tx.ReadRefs(&ref, i) {
			add(&ref)
		}
	}

	return named
}
