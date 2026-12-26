package consensus

import "BluePods/internal/types"

// txStatus is what every node knows of the outcome of a remembered transaction. It
// is shared state: it comes from the transaction and from what every node holds,
// never from what this node alone ran.
type txStatus byte

const (
	// statusRefused marks a transaction refused before any execution.
	statusRefused txStatus = 1

	// statusSucceeded marks a transaction every node ran, or whose declared
	// operations every node applied, with success.
	statusSucceeded txStatus = 2

	// statusFailed marks a transaction every node ran, and that failed.
	statusFailed txStatus = 3

	// statusEntrusted marks a transaction only the holders of its objects ran. The
	// other nodes cannot know how it ended, so a holder does not say it either.
	statusEntrusted txStatus = 4
)

// valid reports whether a stored byte is a status.
func (s txStatus) valid() bool {
	return s >= statusRefused && s <= statusEntrusted
}

// String returns the name published in the transaction's event.
func (s txStatus) String() string {
	switch s {
	case statusRefused:
		return "refused"
	case statusSucceeded:
		return "succeeded"
	case statusFailed:
		return "failed"
	case statusEntrusted:
		return "entrusted"
	default:
		return "invalid"
	}
}

// executedStatus returns the status of a transaction that nothing refused. The
// result this node saw only counts when every node saw it too.
func executedStatus(everyone, success bool) txStatus {
	switch {
	case !everyone:
		return statusEntrusted
	case success:
		return statusSucceeded
	default:
		return statusFailed
	}
}

// setStatus records what every node knows of a processed transaction, over what was
// recorded before.
func (ot *objectTracker) setStatus(validUntil uint64, txHash Hash, status txStatus) {
	_ = ot.db.Set(committedTxKey(validUntil, txHash), []byte{byte(status)})
}

// recordStatus gives a transaction its status and returns the name its event
// publishes. A transaction without a proper hash is not remembered, so it has none.
func (d *DAG) recordStatus(tx *types.Transaction, status txStatus) string {
	txHash, hashed := txCommitHash(tx)
	if !hashed {
		return ""
	}

	d.tracker.setStatus(tx.ValidUntil(), txHash, status)

	return status.String()
}

// runByEveryone reports whether every node runs the transaction's pod call, whatever
// it holds: the call creates an object, modifies nothing, or modifies a singleton it
// names by ID. It reads the transaction and the tracker alone, which every node has.
//
// It is not executedByAll, which answers for a declared deletion and wants every
// mutable object to be a singleton: one is enough here.
func (d *DAG) runByEveryone(tx *types.Transaction) bool {
	if tx.CreatedObjectsReplicationLength() > 0 || tx.MutableRefsLength() == 0 {
		return true
	}

	return d.anyMutable(tx, func(_ Hash, replication uint16) bool { return replication == 0 })
}

// shouldExecute reports whether this node runs the transaction's pod call: every node
// does, or this one holds an object the call modifies.
func (d *DAG) shouldExecute(tx *types.Transaction) bool {
	if d.isHolder == nil || d.runByEveryone(tx) {
		return true
	}

	return d.anyMutable(tx, func(id Hash, replication uint16) bool { return d.isHolder(id, replication) })
}

// anyMutable reports whether match accepts one of the objects a transaction names by
// ID as mutable, given its ID and the replication every node tracks for it.
func (d *DAG) anyMutable(tx *types.Transaction, match func(id Hash, replication uint16) bool) bool {
	var ref types.ObjectRef

	for i := 0; i < tx.MutableRefsLength(); i++ {
		if !tx.MutableRefs(&ref, i) {
			continue
		}

		if id, ok := mutableRefID(&ref); ok && match(id, d.tracker.getReplication(id)) {
			return true
		}
	}

	return false
}
