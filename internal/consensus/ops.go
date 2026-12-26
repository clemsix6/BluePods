package consensus

import (
	"bytes"

	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

const (
	// reparentOp moves an object's parent edge; a transfer is a reparent to a
	// KeyRoot. Matches DeclaredOp.kind=0.
	reparentOp byte = 0

	// deleteOp destroys an object. Matches DeclaredOp.kind=1.
	deleteOp byte = 1
)

// commitDeclaredOps applies a transaction's declared operations and emits the
// commit verdict, returning the fee split so the caller keeps the fee the
// sender already paid regardless of the outcome. A transaction carries EITHER
// declared operations OR a pod call, and an operations transaction replicates
// no created object; a shape breaking either rule is rejected here rather than
// half-applied.
//
// withheldStorage is the deposit deductFees debited but held back from the
// pool. A declared-operation transaction creates no object, so nothing here can
// ever lock it: it is folded into the pool exactly as the failed-execution exit
// folds the deposit a reverted pod call never locked. The shape gate upstream
// makes the only transaction that can arrive here holding one unreachable,
// which is what leaves this the fail-safe rather than the rule — no exit of the
// commit path may drop a debited deposit, whatever shape a later change lets
// through.
func (d *DAG) commitDeclaredOps(tx *types.Transaction, txHash, vertexHash Hash, commitRound uint64, feeSplit FeeSplit, withheldStorage uint64) FeeSplit {
	// The epoch domain leases are measured against is the one the COMMIT ROUND
	// belongs to, the same deterministic mapping ATX proof verification and
	// epoch fee bucketing use. Reading the live epoch counter instead would
	// date a lease by when a node happened to reach the round.
	success := !txHasPodCall(tx) &&
		tx.CreatedObjectsReplicationLength() == 0 &&
		d.handleDeclaredOps(tx, d.commitEpochForRound(commitRound))

	reason := FailNone
	commitReason := ""
	status := statusSucceeded
	if !success {
		reason = FailOps
		commitReason = "declared_ops"
		status = statusRefused
	}

	d.emitTransaction(tx, success, reason)
	events.TxCommitted(txHash, vertexHash, commitRound, success, commitReason, d.recordStatus(tx, status))

	return poolUnlockedStorage(feeSplit, withheldStorage)
}

// handleDeclaredOps validates a transaction's declared operations as one
// all-or-nothing list, then applies them. Validation runs against a staged view
// so each operation sees the effects of the ones before it; the real tracker and
// domain registry are mutated only after the whole list is proven valid, because
// a settled deletion (supply burn, deposit release) cannot be undone. The first
// failing operation rejects the whole list with no effect. An all-zero sender is
// rejected outright so it can never reach the cascade control walk and seize a
// frozen object. epoch is the commit round's epoch, which the lease rules of the
// domain operations are measured against.
func (d *DAG) handleDeclaredOps(tx *types.Transaction, epoch uint64) bool {
	sender, ok := hash32(tx.SenderBytes())
	if !ok || sender == (Hash{}) {
		return false
	}

	ops := genesis.ExtractOperations(tx)
	if len(ops) == 0 {
		return false
	}

	refs := mutableRefIDSet(tx)
	if !opsTargetEveryRef(ops, refs) {
		return false
	}

	staged := newStagedView(d.tracker, d.domains, epoch, d.maxTermEpochs())

	for i := range ops {
		if !staged.validate(sender, ops[i], refs) {
			return false
		}
	}

	if d.deletesLiveCoin(tx, ops) {
		return false
	}

	d.tracker.advanceVersions(tx)
	d.applyDeclaredOps(tx, sender, epoch, staged.maxTerm, ops)

	return true
}

// opsTargetEveryRef reports whether every object the transaction references
// mutably is the target of one of its operations. Only a target has its control
// proven and its stored body rewritten, so a reference no operation targets would
// advance the version of an object the sender may not even own.
func opsTargetEveryRef(ops []genesis.DeclaredOp, refs map[Hash]bool) bool {
	targets := make(map[Hash]bool, len(refs))

	for i := range ops {
		if ops[i].Kind != reparentOp && ops[i].Kind != deleteOp {
			continue
		}

		targets[toHash(ops[i].ObjectID)] = true
	}

	for id := range refs {
		if !targets[id] {
			return false
		}
	}

	return true
}

// deletesLiveCoin reports whether an operation deletes a coin that still backs
// value: a balance, which would leave the coins without being burned, or the
// transaction itself, whose refunds are credited to its gas coin. Coins are
// singletons, so every node reads the same one here.
func (d *DAG) deletesLiveCoin(tx *types.Transaction, ops []genesis.DeclaredOp) bool {
	if d.coinStore == nil {
		return false
	}

	for i := range ops {
		if ops[i].Kind != deleteOp {
			continue
		}

		data := d.coinStore.GetObject(toHash(ops[i].ObjectID))
		if data == nil || types.GetRootAsObject(data, 0).Kind() != types.ObjectKindCoin {
			continue
		}

		balance, err := readCoinBalance(data)
		if err != nil || balance > 0 || bytes.Equal(ops[i].ObjectID, tx.GasCoinBytes()) {
			return true
		}
	}

	return false
}

// applyDeclaredOps runs the effects of an already-validated operation list in
// order against the real tracker and registry. Reparents rebind the parent edge;
// deletes settle the deposit and drop the held body; the domain kinds write the
// name's leaf. Applying in list order against the real state reproduces exactly
// the sequence of states the staged view validated against. maxTerm is the SAME
// lease cap the staged view validated the list against — never re-derived here —
// so apply can never price a term against a different cap than the one that
// proved it fits.
func (d *DAG) applyDeclaredOps(tx *types.Transaction, sender Hash, epoch, maxTerm uint64, ops []genesis.DeclaredOp) {
	txHash, _ := hash32(tx.HashBytes())
	gasCoinID, hasGasCoin := txGasCoinID(tx)

	for i := range ops {
		switch ops[i].Kind {
		case reparentOp:
			d.applyReparent(txHash, ops[i])
		case deleteOp:
			d.applyDelete(txHash, gasCoinID, hasGasCoin, ops[i])
		default:
			d.applyDomainOp(txHash, sender, epoch, maxTerm, ops[i])
		}
	}
}

// applyReparent rebinds an object's parent edge, rewrites the stored body's
// owner bytes and version to mirror the new parent reference and the
// tracker's already version-bumped state, and emits the reparent event with
// that same version. The tracker edge and the body owner/version are
// rewritten in the same apply step, so no reader on this node ever sees the
// tracker parent and the body owner disagree, and a held copy's version never
// falls behind the version-conflict check a follow-up mutation is validated
// against.
func (d *DAG) applyReparent(txHash Hash, op genesis.DeclaredOp) {
	objID := toHash(op.ObjectID)
	parent := toHash(op.Target)
	version := d.tracker.getVersion(objID)

	d.tracker.setParent(objID, op.TargetKind, parent)
	d.rewriteBodyOwner(objID, op.TargetKind, parent, version)
	events.ObjectReparented(objID, txHash, op.TargetKind, parent, version)

	if d.indexer != nil {
		d.indexer.ApplyEdge(objID, op.TargetKind, parent)
	}
}

// rewriteBodyOwner rewrites a reparented object's stored body owner bytes,
// parent kind, and version wherever a current copy lives, restoring the invariant
// that body owner bytes equal the current parent bytes and body version
// equals the tracker's version for every reader (gas ownership, mutable-ref
// ownership, GetObject, pod execution, the daemon's attestation collection).
// It rewrites the consensus-side coin store, where singletons and held
// copies the ownership checks read live, and fires the state hook for the
// state-held body. A body absent from either store is a no-op, and so is a stale
// one, left behind by a node that no longer holds the object.
func (d *DAG) rewriteBodyOwner(objID Hash, kind byte, parent Hash, version uint64) {
	if d.coinStore != nil {
		if data := d.coinStore.GetObject(objID); data != nil {
			if moved, ok := types.Reparent(data, parent, kind, version); ok {
				d.coinStore.SetObject(moved)
			}
		}
	}

	if d.onObjectReparented != nil {
		d.onObjectReparented(objID, kind, parent, version)
	}
}

// applyDelete settles a deletion — release the deposit, refund/burn 95/5, remove
// the tracker entry, and emit state.object.deleted — then fires the body-drop
// hook so a holder discards the stored content (a non-holder no-ops).
func (d *DAG) applyDelete(txHash, gasCoinID Hash, hasGasCoin bool, op genesis.DeclaredOp) {
	objID := toHash(op.ObjectID)

	refund := d.settleDeletion(objID, gasCoinID, hasGasCoin)
	events.ObjectDeleted(objID, txHash, refund)

	if d.onObjectDeleted != nil {
		d.onObjectDeleted(objID)
	}
}

// txHasPodCall reports whether a transaction carries a pod call — a non-empty
// function name or a non-zero pod target. A declared-operation transaction
// carries neither: operations and pod execution are mutually exclusive, and so
// are operations and the replication entries commitDeclaredOps checks beside
// this one — two clauses of one family. validation.ValidateShape is the gate
// that enforces the family, at ingress and again on this path; the checks here
// are the commit side's own reading of the same rule, kept in step with it
// (validation's txHasPodCall mirrors this predicate byte for byte) so a shape
// slipping past the gate is still refused rather than half-applied.
func txHasPodCall(tx *types.Transaction) bool {
	if len(tx.FunctionName()) > 0 {
		return true
	}

	for _, b := range tx.PodBytes() {
		if b != 0 {
			return true
		}
	}

	return false
}

// mutableRefIDSet collects the 32-byte IDs of a transaction's mutable refs, so a
// declared operation can require its target be a version-tracked mutable ref,
// whose declared version the commit path has already checked.
func mutableRefIDSet(tx *types.Transaction) map[Hash]bool {
	set := make(map[Hash]bool, tx.MutableRefsLength())

	var ref types.ObjectRef
	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		if id, ok := mutableRefID(&ref); ok {
			set[id] = true
		}
	}

	return set
}

// hash32 copies a 32-byte slice into a Hash, reporting ok=false for any other
// length.
func hash32(b []byte) (Hash, bool) {
	if len(b) != 32 {
		return Hash{}, false
	}

	var h Hash
	copy(h[:], b)

	return h, true
}

// toHash copies up to 32 bytes into a Hash. Callers use it only after hash32 has
// already proven the slice is exactly 32 bytes during validation.
func toHash(b []byte) Hash {
	var h Hash
	copy(h[:], b)

	return h
}
