package consensus

// freezeFounders makes the founders the committee of epoch 0, whatever the disk or a
// snapshot said. New calls it after every option, so nothing can install another
// committee behind it, and before the index is rebuilt from the frozen holders.
//
// The committee is a copy: the live set starts as the same founders and then moves
// with registrations and bonds, which must not reach it. No eligible set goes with
// it, so every founder is designated from the first round. Two honest nodes that
// disagreed on any of this would decide the same rounds differently.
func (d *DAG) freezeFounders(founders *ValidatorSet) {
	d.startCommittedMembers(founders)

	switch d.currentEpoch {
	case 0:
		// Epoch 0 has no previous epoch, and its forward proxy is itself.
		d.epochHolders, d.eligibleHolders = snapshotOf(founders), nil
		d.prevEpochHolders, d.prevEligibleHolders = nil, nil
		d.nextEpochHolders, d.nextEligibleHolders = nil, nil
	case 1:
		d.prevEpochHolders, d.prevEligibleHolders = snapshotOf(founders), nil
	}

	// No goroutine runs yet, so there is nothing to race.
	d.publishEpochMirror()
}

// startCommittedMembers makes the founders the committed members of a fresh chain.
// A restart or a sync has already installed the set its committed history gives.
func (d *DAG) startCommittedMembers(founders *ValidatorSet) {
	if d.committedMembers != nil {
		return
	}

	d.committedMembers = make(map[Hash]bool, founders.Len())
	for _, v := range founders.All() {
		d.committedMembers[v.Pubkey] = true
	}
}

// WithSyncedValidators gives the live validator set when it is not the founders: the
// one of the last committed round, restored from disk or carried by a snapshot.
func WithSyncedValidators(infos []*ValidatorInfo) Option {
	return func(d *DAG) {
		live := NewValidatorSet(nil)
		for _, v := range infos {
			live.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)

			// AddWithStake builds holder snapshots too and leaves the reward coin
			// out. Without it this node would skip credits every other node applies.
			live.SetRewardCoin(v.Pubkey, v.RewardCoin)
		}

		d.validators = live
	}
}
