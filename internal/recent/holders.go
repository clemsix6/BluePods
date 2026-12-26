package recent

import (
	"unsafe"

	"BluePods/internal/consensus"
)

// holderSize is the memory counted for one validator of a set kept.
const holderSize = int(unsafe.Sizeof(consensus.ValidatorInfo{}))

// epochHolders is the validator set of an epoch, kept while a round of that epoch is held.
type epochHolders struct {
	set    *consensus.ValidatorSet // set is the last set told for the epoch, by reference
	rounds int                     // rounds is the number of rounds held that belong to the epoch
	bytes  int                     // bytes is the memory counted for the set
}

// newEpochHolders measures a set, before the lock is taken. It returns nil without a set.
func newEpochHolders(set *consensus.ValidatorSet) *epochHolders {
	if set == nil {
		return nil
	}

	return &epochHolders{set: set, bytes: set.Len() * holderSize}
}

// HoldersAt returns the last validator set told for an epoch, nil when no round held belongs to it.
func (w *Window) HoldersAt(epoch uint64) *consensus.ValidatorSet {
	w.mu.RLock()
	defer w.mu.RUnlock()

	held := w.holders[epoch]
	if held == nil {
		return nil
	}

	return held.set
}

// keepHolders keeps the set of a round's epoch as long as the round is held. The set of an
// epoch may grow while validators register, so the last one told replaces the one before.
func (w *Window) keepHolders(entry *roundEntry, epoch uint64, told *epochHolders) {
	if told == nil {
		return
	}

	held := w.holders[epoch]
	if held == nil {
		held = &epochHolders{}
		w.holders[epoch] = held
	}

	w.bytes += told.bytes - held.bytes
	held.set, held.bytes = told.set, told.bytes
	held.rounds++
	entry.epoch, entry.keeps = epoch, true
}

// releaseHolders forgets the set of an epoch with its last round.
func (w *Window) releaseHolders(entry *roundEntry) {
	if !entry.keeps {
		return
	}

	held := w.holders[entry.epoch]
	held.rounds--
	if held.rounds == 0 {
		delete(w.holders, entry.epoch)
		w.bytes -= held.bytes
	}
}
