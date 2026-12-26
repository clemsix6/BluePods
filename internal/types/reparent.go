package types

// Reparent returns a copy of a stored object under a new parent, stamped with the
// version the tracker advanced to. The copy must be current: one version behind, or
// already stamped by an earlier move of the same transaction. A node that stopped
// holding an object keeps its last copy, and stamping that one would pass an old
// content off as the current one. ok is false for such a copy, which stays as it is.
func Reparent(data []byte, parent [32]byte, parentKind byte, version uint64) (moved []byte, ok bool) {
	next := GetRootAsObject(data, 0).UnPack()
	if next.Version != version && next.Version+1 != version {
		return nil, false
	}

	next.Owner, next.ParentKind, next.Version = parent[:], parentKind, version

	return next.Encode(), true
}
