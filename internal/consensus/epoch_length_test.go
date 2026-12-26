package consensus

import (
	"testing"

	"BluePods/internal/genesis"
)

// TestEpochGraceFitsShortestEpoch checks that attestations of the previous epoch
// stop being accepted within the shortest epoch a network file may hold.
func TestEpochGraceFitsShortestEpoch(t *testing.T) {
	if EpochGraceRounds > genesis.MinEpochLength {
		t.Fatalf("grace window %d outlasts the shortest epoch %d", EpochGraceRounds, genesis.MinEpochLength)
	}
}
