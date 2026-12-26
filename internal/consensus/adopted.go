package consensus

import (
	"encoding/binary"
	"fmt"

	"BluePods/internal/storage"
)

// stateAdoptedKey marks a data directory whose committed state the node owning
// it has adopted as its OWN: it either originated that state (a genesis
// bootstrap) or proved it before going live on it (a verified join). The
// marker is what separates a restart from a join, and it is deliberately a
// durable local fact rather than anything derivable from the state itself —
// see HasAdoptedState.
var stateAdoptedKey = metaKey("stateAdopted")

// stateAdoptedMark is the marker's value. Only its presence carries meaning.
var stateAdoptedMark = []byte{1}

// MarkStateAdopted records that the committed state in this data directory is
// the node's own, so a later start resumes from it instead of re-adopting
// state from a peer.
//
// It is for a node that originates its state: cmd/node's runBootstrap, gated on
// cfg.Bootstrap so only a genuine genesis start marks. That function is also
// Run's general fallthrough for any node with no upstream — neither --bootstrap
// nor --bootstrap-addr — and no resumable local state, and marking on that
// branch too would launder a refused join's residue into adopted state. A node
// that joined goes through AdoptState.
func MarkStateAdopted(db *storage.Storage) error {
	if err := db.Set(stateAdoptedKey, stateAdoptedMark); err != nil {
		return fmt.Errorf("persist adopted-state marker:\n%w", err)
	}

	return nil
}

// AdoptState makes the state this DAG was given the node's own, once the join has
// proved it (the snapshot has been attested by a stake quorum of the checkpointed
// validator set). A join the gate refuses never reaches it, which is what keeps
// the unverified snapshot such a join leaves on disk from being resumed as if it
// were the node's own.
//
// The mark lands together with the cursor, the epoch and the validators, which a
// joined node otherwise holds only in memory until it commits a round. Everything
// else the join wrote is already ahead of it in the log, so a directory that
// carries the mark is complete, whatever moment the node dies at.
func (d *DAG) AdoptState() {
	d.commitMu.Lock()
	defer d.commitMu.Unlock()

	mark := storage.KeyValue{Key: stateAdoptedKey, Value: stateAdoptedMark}
	d.store.saveCommitCursorBatch(d.lastCommitted, append(d.epochStateKVs(), d.liveValidatorsKV(), mark))
}

// HasAdoptedState reports whether this data directory holds committed state the
// node may resume from: the marker above, plus the committed state it vouches
// for (a commit cursor past genesis and the live validator set persisted with
// it, both written in the same batch by advanceCommitCursor).
//
// The marker is required, and the committed state alone is NOT enough, because
// a join refused by the verification gate leaves exactly that state behind: the
// sync path applies the source's snapshot to local storage and runs the commit
// loop over it BEFORE the gate decides, so a refused join's directory holds a
// cursor and a validator set that came off the wire. Resuming on those would
// let a supervisor's restart loop walk around the gate one crash at a time.
func HasAdoptedState(db *storage.Storage) bool {
	if mark, err := db.Get(stateAdoptedKey); err != nil || len(mark) == 0 {
		return false
	}

	cursor, err := db.Get(commitCursorKey)
	if err != nil || len(cursor) < 8 || binary.BigEndian.Uint64(cursor) == 0 {
		return false
	}

	live, _ := loadLiveValidators(db)

	return len(live) > 0
}
