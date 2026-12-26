package events

import "log/slog"

// EpochTransitioned marks the epoch boundary landing on epoch, carrying the
// hex pubkeys that gained and lost a holder seat. One that lost it stays a member until
// its last epoch is paid: stake.released marks the end of its departure.
func EpochTransitioned(epoch uint64, added, removed []string) {
	emit(EvEpochTransitioned, slog.Uint64("epoch", epoch), slog.Any("added", added), slog.Any("removed", removed))
}

// ValidatorRegistered marks validator (re-)registering with quicAddr.
func ValidatorRegistered(validator [32]byte, quicAddr string) {
	emit(EvValidatorRegistered, hexAttr("validator", validator), slog.String("quic_addr", quicAddr))
}

// ValidatorDeregistered marks validator asking to leave: it loses its holder seat at an
// epoch boundary, the next one unless churn limiting puts it off.
func ValidatorDeregistered(validator [32]byte) {
	emit(EvValidatorDeregistered, hexAttr("validator", validator))
}

// ValidatorsFrozen marks the index's validator tree rebuilt from epoch's
// holder snapshot, carrying that tree's root and the number of leaves in it.
// The root is the epoch's validator-set commitment: it is what an operator
// reads from a node it trusts to publish the checkpoint a joining node pins
// with --trust-checkpoint, and it changes only when the frozen set does.
func ValidatorsFrozen(epoch uint64, root [32]byte, validators int) {
	emit(EvValidatorsFrozen, slog.Uint64("epoch", epoch), hexAttr("root", root), slog.Int("validators", validators))
}

// RewardsDistributed marks an epoch's pool, its fees and any issuance, credited across
// the validators that held a seat in it. epoch is the rewarded epoch, not the open one.
func RewardsDistributed(epoch, pool uint64, validators int) {
	emit(EvRewardsDistributed, slog.Uint64("epoch", epoch), slog.Uint64("pool", pool), slog.Int("validators", validators))
}
