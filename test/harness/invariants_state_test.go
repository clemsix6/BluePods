package harness

import (
	"testing"

	"BluePods/internal/network"
)

// held builds a held object whose body agrees with its tracker.
func held(id byte, version uint64, digest byte) network.HeldObject {
	return network.HeldObject{
		ID: [32]byte{id}, Version: version, TrackedVersion: version, OwnerTracked: true, Digest: [32]byte{digest},
	}
}

// sweepOf builds a sweep where node i holds objects[i].
func sweepOf(objects ...[]network.HeldObject) map[int]network.FingerprintResponse {
	fps := make(map[int]network.FingerprintResponse, len(objects))
	for i, objs := range objects {
		fps[i] = network.FingerprintResponse{Objects: objs}
	}

	return fps
}

// TestCheckObjectsAcceptsAgreeingHolders asserts identical copies pass, whichever
// subset of nodes holds an object, and that a holder still one version behind is
// not a contradiction.
func TestCheckObjectsAcceptsAgreeingHolders(t *testing.T) {
	fps := sweepOf(
		[]network.HeldObject{held(1, 3, 0xAA), held(2, 1, 0xBB)},
		[]network.HeldObject{held(1, 3, 0xAA)},
		[]network.HeldObject{held(1, 2, 0xA0), held(2, 1, 0xBB)},
		nil,
	)

	if err := checkObjects(fps); err != nil {
		t.Fatalf("agreeing holders flagged: %v", err)
	}
}

// TestCheckObjectsDetectsDriftingCopies asserts each way a held body can be wrong
// is flagged: different bytes on two holders, a version the tracker does not
// have, an owner the tracker does not know.
func TestCheckObjectsDetectsDriftingCopies(t *testing.T) {
	staleVersion := held(1, 3, 0xAA)
	staleVersion.TrackedVersion = 4

	unknownOwner := held(1, 3, 0xAA)
	unknownOwner.OwnerTracked = false

	cases := map[string]map[int]network.FingerprintResponse{
		"different bytes": sweepOf([]network.HeldObject{held(1, 3, 0xAA)}, nil, []network.HeldObject{held(1, 3, 0xAB)}),
		"stale version":   sweepOf(nil, []network.HeldObject{staleVersion}),
		"unknown owner":   sweepOf([]network.HeldObject{unknownOwner}),
	}

	for name, fps := range cases {
		if err := checkObjects(fps); err == nil {
			t.Errorf("%s: expected a violation", name)
		}
	}
}

// frozenLine builds a fabricated epoch.validators.frozen event line.
func frozenLine(t *testing.T, epoch uint64, root string) []byte {
	t.Helper()

	return eventLine(t, "epoch.validators.frozen", map[string]any{"epoch": epoch, "root": root, "validators": 5})
}

// TestCheckFrozenSetsDetectsDivergence asserts two nodes freezing different sets
// for one epoch are flagged, even when a later epoch agrees again.
func TestCheckFrozenSetsDetectsDivergence(t *testing.T) {
	n0 := nodeWithEvents(t, 0, frozenLine(t, 1, "aa"), frozenLine(t, 2, "cc"))
	n1 := nodeWithEvents(t, 1, frozenLine(t, 1, "bb"), frozenLine(t, 2, "cc"))

	if err := checkFrozenSets([]*Node{n0, n1}); err == nil {
		t.Fatal("expected a violation for epoch 1 frozen two different ways")
	}
}

// TestCheckFrozenSetsComparesLastFreezeOnly asserts the intermediate refreezes of
// the genesis committee, and a joiner that never saw them, are accepted.
func TestCheckFrozenSetsComparesLastFreezeOnly(t *testing.T) {
	founder := nodeWithEvents(t, 0, frozenLine(t, 0, "a1"), frozenLine(t, 0, "a2"), frozenLine(t, 0, "a3"))
	joiner := nodeWithEvents(t, 1, frozenLine(t, 0, "a2"), frozenLine(t, 0, "a3"))

	if err := checkFrozenSets([]*Node{founder, joiner}); err != nil {
		t.Fatalf("intermediate refreezes flagged: %v", err)
	}
}
