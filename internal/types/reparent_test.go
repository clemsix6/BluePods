package types

import (
	"math"
	"testing"
)

// TestReparent verifies only a current copy moves, keeping everything but its place
// and its version.
func TestReparent(t *testing.T) {
	parent := [32]byte{0xB2}

	cases := map[string]struct {
		held    uint64 // held is the version of the stored copy
		tracked uint64 // tracked is the version the tracker advanced to
		moves   bool   // moves is whether the copy is rewritten
	}{
		"one behind":                 {held: 7, tracked: 8, moves: true},
		"moved twice in one go":      {held: 8, tracked: 8, moves: true},
		"two behind":                 {held: 6, tracked: 8},
		"far behind":                 {held: 0, tracked: 8},
		"ahead of the tracker":       {held: 9, tracked: 8},
		"at the end of the versions": {held: math.MaxUint64, tracked: 1},
	}

	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			held := &ObjectT{Id: make([]byte, 32), Version: c.held, Owner: make([]byte, 32), Replication: 10,
				Content: []byte("content"), Fees: 5, Kind: ObjectKindObject}

			data, ok := Reparent(held.Encode(), parent, 1, c.tracked)
			if ok != c.moves {
				t.Fatalf("moved = %v, want %v", ok, c.moves)
			}
			if !ok {
				return
			}

			got := GetRootAsObject(data, 0).UnPack()
			if [32]byte(got.Owner) != parent || got.ParentKind != 1 || got.Version != c.tracked {
				t.Fatalf("moved to %x (kind %d) at version %d", got.Owner, got.ParentKind, got.Version)
			}
			if string(got.Content) != "content" || got.Fees != 5 || got.Replication != 10 {
				t.Fatalf("the move changed something else: %+v", got)
			}
		})
	}
}
