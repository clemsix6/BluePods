package events

import "log/slog"

// PeerConnected marks peer (its hex pubkey) reached, by the first connection that links
// it to this node.
func PeerConnected(peer string) {
	emit(EvPeerConnected, slog.String("peer", peer))
}

// PeerDisconnected marks peer (its hex pubkey) gone, with the last connection that linked
// it to this node.
func PeerDisconnected(peer string) {
	emit(EvPeerDisconnected, slog.String("peer", peer))
}

// PartitionApplied marks the local blocklist populated with blocked (hex
// pubkeys), a test-hooks-only operation.
func PartitionApplied(blocked []string) {
	emit(EvPartitionApplied, slog.Any("blocked", blocked))
}

// PartitionCleared marks the local blocklist emptied, a test-hooks-only
// operation.
func PartitionCleared() {
	emit(EvPartitionCleared)
}
