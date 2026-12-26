package consensus

import "BluePods/internal/storage"

// adoptedNetworkKey holds the fingerprint of the network whose state the node owning
// this data directory has adopted as its OWN: it either wrote that state at genesis or
// proved it before going live on it. It is what separates a restart from a join, and
// it is deliberately a durable local fact rather than anything derivable from the
// state itself (see AdoptedNetwork).
var adoptedNetworkKey = metaKey("adoptedNetwork")

// AdoptState makes the state this DAG was given the node's own, once the join has
// proved it (the snapshot has been attested by a stake quorum of the checkpointed
// validator set). A join the gate refuses never reaches it, which is what keeps
// the unverified snapshot such a join leaves on disk from being resumed as if it
// were the node's own.
//
// Everything else the join wrote is already ahead of the record in the log, so a
// directory that carries the fingerprint is complete, whatever moment the node dies at.
func (d *DAG) AdoptState(network [32]byte) {
	d.commitMu.Lock()
	defer d.commitMu.Unlock()

	d.recordAdoption(network)
}

// recordAdoption writes, together, the fingerprint of the network and all a restart
// reads beside it: the commit cursor, the epoch state and the live validators, which a
// node that has committed no round yet otherwise holds only in memory. The caller must
// hold commitMu.
func (d *DAG) recordAdoption(network [32]byte) {
	fingerprint := storage.KeyValue{Key: adoptedNetworkKey, Value: network[:]}
	d.store.saveCommitCursorBatch(d.lastCommitted, append(d.epochStateKVs(), d.liveValidatorsKV(), fingerprint))
}

// AdoptedNetwork returns the fingerprint of the network whose state this data
// directory holds as the node's own. ok is false when it holds none.
//
// The record is complete whenever the fingerprint is there, so nothing else is
// checked: a commit cursor at zero is a genesis whose first round is still to be
// decided. The reverse does not hold. A join refused by the verification gate leaves
// a cursor and a validator set that came off the wire, and resuming on those would
// let a supervisor's restart loop walk around the gate one crash at a time.
func AdoptedNetwork(db *storage.Storage) (id [32]byte, ok bool) {
	value, err := db.Get(adoptedNetworkKey)
	if err != nil || len(value) != len(id) {
		return id, false
	}

	copy(id[:], value)

	return id, true
}
