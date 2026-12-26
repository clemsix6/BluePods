package consensus

// roundIsRelaxed reports whether a round may be certified by less than the strict
// BFT quorum. None may: the founding committee is staked before the first round, so
// a strict quorum is reachable from there on.
func (d *DAG) roundIsRelaxed(round uint64) bool {
	return false
}

// recordCommittedMember admits a validator to the committed member set, from a
// committed register_validator transaction. It reads committed membership only, so
// an optimistic self-add (AddValidator, still uncommitted) never enters a frozen
// committee. The committee of the epoch in progress is untouched: the member joins
// the one the next boundary freezes. The caller holds commitMu.
func (d *DAG) recordCommittedMember(pubkey Hash) {
	if d.committedMembers[pubkey] {
		return // already committed: no membership change
	}

	d.committedMembers[pubkey] = true

	// The set drives the boundary committee freeze, so it must reach disk with the
	// cursor of the round that changed it.
	d.regimeDirty = true
}
