package sync

import (
	"testing"

	"BluePods/internal/types"
)

// TestComputeFingerprint_ReportsStoredObjects verifies the fingerprint describes
// every stored body beside the tracker's view of it, so a replicated object's
// drift, which the checksum excludes, is still visible to the harness.
func TestComputeFingerprint_ReportsStoredObjects(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	agreed, stale, elsewhere := [32]byte{0x01}, [32]byte{0x02}, [32]byte{0x03}
	stranger := [32]byte{0xAA}

	dag.TrackObject(agreed, 1, 5, 0, 0, [32]byte{})
	dag.TrackObject(stale, 4, 5, 0, 0, stranger)
	dag.TrackObject(elsewhere, 1, 5, 0, 0, [32]byte{})

	st.SetObject(buildTestObjectWithReplication(agreed, 1, []byte("same"), 5))
	st.SetObject(buildTestObjectWithReplication(stale, 3, []byte("old"), 5))

	before := ComputeFingerprint(dag, st)
	if len(before.Objects) != 2 {
		t.Fatalf("got %d stored objects, want the 2 whose body is local", len(before.Objects))
	}

	if o := before.Objects[0]; o.ID != agreed || o.Version != o.TrackedVersion || !o.OwnerTracked || o.Replication != 5 {
		t.Errorf("agreed object misreported: %+v", o)
	}
	if o := before.Objects[1]; o.ID != stale || o.Version != 3 || o.TrackedVersion != 4 || o.OwnerTracked {
		t.Errorf("stale object misreported: %+v", o)
	}

	st.SetObject(buildTestObjectWithReplication(agreed, 1, []byte("diff"), 5))

	after := ComputeFingerprint(dag, st)
	if after.Objects[0].Digest == before.Objects[0].Digest {
		t.Error("digest unchanged after a replicated body changed")
	}
	if after.Checksum != before.Checksum {
		t.Error("checksum moved on holder-scoped content: holders and non-holders would never converge")
	}
}

// buildTestCoin serializes a coin holding balance.
func buildTestCoin(id [32]byte, balance uint64) []byte {
	coin := types.ObjectT{
		Id:      id[:],
		Owner:   make([]byte, 32),
		Content: types.CoinContent(balance),
		Kind:    types.ObjectKindCoin,
	}

	return coin.Encode()
}

// TestComputeFingerprint_SumsStoredCoins verifies CoinsHeld adds up what the coins
// really hold, ignoring an object that only has the size of one.
func TestComputeFingerprint_SumsStoredCoins(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	for i, balance := range []uint64{700, 41} {
		id := [32]byte{byte(i + 1)}
		dag.TrackObject(id, 1, 0, 0, 0, [32]byte{})
		st.SetObject(buildTestCoin(id, balance))
	}

	lookalike := [32]byte{0x09}
	dag.TrackObject(lookalike, 1, 0, 0, 0, [32]byte{})
	st.SetObject(buildTestObjectWithReplication(lookalike, 1, []byte("lookcoin"), 0))

	if got := ComputeFingerprint(dag, st).CoinsHeld; got != 741 {
		t.Fatalf("CoinsHeld = %d, want 741", got)
	}
}
