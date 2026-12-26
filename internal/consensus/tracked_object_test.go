package consensus

import (
	"slices"
	"testing"
	"time"
)

// newIdleDAG returns a DAG whose rounds only move when the test moves them.
func newIdleDAG(t *testing.T) *DAG {
	t.Helper()

	validators, vs := newTestValidatorSet(1)

	return New(newTestStorage(t), vs, nil, testSystemPod, 0, validators[0].privKey, nil, WithDeferredStart())
}

// TestTrackedObject_SeesOnlyCompleteRounds checks what is read of an object while a round is
// applied is what the round before left: a holder's copy moves later in that round.
func TestTrackedObject_SeesOnlyCompleteRounds(t *testing.T) {
	dag, id := newIdleDAG(t), Hash{0x01}

	require := func(when string, version uint64, tracked bool) {
		t.Helper()

		gotVersion, replication, gotTracked := dag.TrackedObject(id)
		if gotVersion != version || gotTracked != tracked || (tracked && replication != 3) {
			t.Fatalf("%s: version %d, replication %d, tracked %v", when, gotVersion, replication, gotTracked)
		}
	}

	require("before it exists", 0, false)
	dag.TrackObject(id, 5, 3, 0, 0, Hash{})
	require("once created", 5, true)

	dag.store.ledger.Begin()
	dag.TrackObject(id, 6, 3, 0, 0, Hash{})
	require("during the round that changes it", 5, true)
	dag.store.ledger.Commit()
	require("after that round", 6, true)

	dag.tracker.deleteObject(id)
	require("once deleted", 0, false)
}

// TestIfObjectAt checks a write bound to an object's version only runs while the object is
// at that version, and that no round can commit meanwhile.
func TestIfObjectAt(t *testing.T) {
	dag, id := newIdleDAG(t), Hash{0x01}

	wrote := func(version uint64) bool {
		ran := false
		reported := dag.IfObjectAt(id, version, func() {
			ran = true
			if dag.commitMu.TryLock() {
				t.Error("a round could commit during the write")
				dag.commitMu.Unlock()
			}
		})
		if reported != ran {
			t.Fatalf("reported %v, ran %v", reported, ran)
		}

		return ran
	}

	if wrote(0) {
		t.Error("wrote an object that never existed")
	}

	dag.TrackObject(id, 5, 3, 0, 0, Hash{})
	if !wrote(5) {
		t.Error("refused the committed version")
	}
	if wrote(4) || wrote(6) {
		t.Error("wrote another version than the committed one")
	}

	dag.tracker.deleteObject(id)
	if wrote(5) {
		t.Error("wrote a deleted object")
	}
}

// TestScanObjects_WaitsForTheRound checks a scan started from inside a round, as an epoch
// change does, reads the objects as that round leaves them.
func TestScanObjects_WaitsForTheRound(t *testing.T) {
	dag, id := newIdleDAG(t), Hash{0x01}

	dag.commitMu.Lock()
	dag.store.ledger.Begin()
	dag.TrackObject(id, 0, 3, 0, 0, Hash{})

	var tracked bool
	found := make(chan []Hash, 1)
	go func() {
		found <- dag.ScanObjects(func([32]byte, uint16) bool { return true }, func(id [32]byte) bool {
			_, _, tracked = dag.TrackedObject(id)
			return false
		}).NeedFetch
	}()

	select {
	case <-found:
		t.Fatal("the scan did not wait for the round")
	case <-time.After(50 * time.Millisecond):
	}
	dag.store.ledger.Commit()
	dag.commitMu.Unlock()

	if ids := <-found; !slices.Equal(ids, []Hash{id}) || !tracked {
		t.Errorf("found %x, tracked %v", ids, tracked)
	}
}
