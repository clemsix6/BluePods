package consensus

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"
)

// exportedRegimeState returns the regime state of a node in epoch 1 with every kind of
// record filled.
func exportedRegimeState(t *testing.T) []byte {
	t.Helper()

	vals, founders := newTestValidatorSet(4)
	dag := openFounded(t, newTestStorage(t), founders)
	for _, v := range vals {
		markProduced(dag, v)
	}
	register(t, dag, newTestValidator())

	dag.commitMu.Lock()
	dag.transitionEpoch(foundingEpochLen)
	dag.epochFees = map[uint64]uint64{0: 12, 1: 34}
	dag.epochRoundsProduced = map[uint64]map[Hash]uint64{0: {vals[0].pubKey: 5}, 1: {vals[1].pubKey: 2}}
	dag.epochAdditions = []Hash{vals[2].pubKey}
	dag.pendingRemovals = memberSetOf(vals[3:])
	dag.commitMu.Unlock()

	_, blob := dag.ExportRegimeState()

	return blob
}

// TestRegimeStateRefusedUnlessWhole checks that a joiner takes the state a peer exports
// and refuses every truncation of it, any trailing byte, and the layout that carried a
// latch after the epoch.
func TestRegimeStateRefusedUnlessWhole(t *testing.T) {
	blob := exportedRegimeState(t)
	if err := CheckRegimeState(blob); err != nil {
		t.Fatalf("exported state refused: %v", err)
	}

	for n := range blob {
		if CheckRegimeState(blob[:n]) == nil {
			t.Fatalf("state cut at %d of %d bytes accepted", n, len(blob))
		}
	}

	if CheckRegimeState(append(bytes.Clone(blob), 0)) == nil {
		t.Error("state with a trailing byte accepted")
	}

	const latchSize = 1 + 8
	former := append(bytes.Clone(blob[:8]), make([]byte, latchSize)...)
	if CheckRegimeState(append(former, blob[8:]...)) == nil {
		t.Error("state of the former layout accepted")
	}
}

// TestRefusedRegimeStateChangesNothing checks that a refused state leaves a node as it
// was built, rather than in part of what a peer sent.
func TestRefusedRegimeStateChangesNothing(t *testing.T) {
	_, founders := newTestValidatorSet(4)
	blob := exportedRegimeState(t)

	_, want := openFounded(t, newTestStorage(t), founders).ExportRegimeState()
	_, got := openFounded(t, newTestStorage(t), founders, WithSyncedRegimeState(blob[:len(blob)-1])).ExportRegimeState()

	if !bytes.Equal(got, want) {
		t.Fatal("a refused regime state was partly adopted")
	}
}

// TestRegimeStateReplacesTheAccumulators checks that a snapshot whose fees, liveness,
// additions and departures are empty empties those the node held.
func TestRegimeStateReplacesTheAccumulators(t *testing.T) {
	vals, founders := newTestValidatorSet(4)
	_, blob := openFounded(t, newTestStorage(t), founders).ExportRegimeState()

	db := newTestStorage(t)
	before := openFounded(t, db, founders)
	before.epochFees = map[uint64]uint64{0: 12}
	before.epochRoundsProduced = map[uint64]map[Hash]uint64{0: {vals[0].pubKey: 5}}
	before.epochAdditions = []Hash{vals[2].pubKey}
	before.pendingRemovals = memberSetOf(vals[3:])
	persistAt(before, 3)

	if _, got := openFounded(t, db, founders, WithSyncedRegimeState(blob)).ExportRegimeState(); !bytes.Equal(got, blob) {
		t.Fatal("the node kept accumulators of its own beside the snapshot's")
	}
}

// TestPerEpochCountersBoundedByTheirBytes checks that the number of epochs a peer
// announces is held against the bytes that follow before any memory is reserved.
func TestPerEpochCountersBoundedByTheirBytes(t *testing.T) {
	exact := encodePerEpochCounters(map[uint64]map[Hash]uint64{3: {{1}: 7}, 4: {{2}: 9}})
	if got := decodePerEpochCounters(exact); len(got) != 2 || got[3][Hash{1}] != 7 || got[4][Hash{2}] != 9 {
		t.Fatalf("as many epochs as the bytes hold: decoded %v", got)
	}

	onePast := bytes.Clone(exact)
	binary.BigEndian.PutUint32(onePast, 3)
	if got := decodePerEpochCounters(onePast); got != nil {
		t.Fatalf("one epoch more than the bytes hold: decoded %v", got)
	}

	const announced = 1 << 20
	huge := append(binary.BigEndian.AppendUint32(nil, announced), make([]byte, 64)...)
	if got := allocatedBy(func() { decodePerEpochCounters(huge) }); got > announced {
		t.Fatalf("%d bytes reserved for a record of %d", got, len(huge))
	}
}

// allocatedBy returns the bytes the heap handed out while f ran.
func allocatedBy(f func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)

	return after.TotalAlloc - before.TotalAlloc
}
