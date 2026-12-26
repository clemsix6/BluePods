package consensus

import (
	"math"
	"testing"

	"BluePods/internal/types"
)

// vertexHashOf returns the identity a serialized vertex declares.
func vertexHashOf(data []byte) Hash {
	return hashFrom(types.GetRootAsVertex(data, 0).HashBytes())
}

// newPendingDAG builds a node with a four-validator committee and no background
// loop, so the test alone decides when the pending buffer moves.
func newPendingDAG(t *testing.T) ([]testValidator, *DAG) {
	t.Helper()

	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
	dag.Close()
	setEqualStake(dag, vals, 25)

	return vals, dag
}

// buildOrphan builds a signed vertex whose only parent, attributed to a known
// validator, exists nowhere, so the vertex can only wait.
func buildOrphan(t *testing.T, v testValidator, round uint64, parentProducer testValidator) []byte {
	t.Helper()

	absent := parentLink{hash: Hash{0xFA, 0xCE, byte(round), byte(round >> 8)}, producer: parentProducer.pubKey}

	return buildTestVertexWithParentLinks(t, v, round, 0, []parentLink{absent})
}

// pendingRounds returns the rounds the buffer holds for the producer once shares are
// applied.
func pendingRounds(dag *DAG, producer Hash) map[uint64]bool {
	dag.pendingMu.Lock()
	defer dag.pendingMu.Unlock()
	dag.settlePendingShares()

	rounds := make(map[uint64]bool)
	for _, entry := range dag.pendingVertices {
		if entry.producer == producer {
			rounds[entry.round] = true
		}
	}

	return rounds
}

// TestPendingBuffer_UnknownProducersShareOneBound floods the node from several
// strangers. Keys cost nothing, so a bound per stranger would be no bound: together
// they must stay within one share, and never cost a committee member its entry.
func TestPendingBuffer_UnknownProducersShareOneBound(t *testing.T) {
	vals, dag := newPendingDAG(t)
	strangers := []testValidator{newTestValidator(), newTestValidator(), newTestValidator()}

	const last = maxPendingShareEntries + 30
	dag.AddVertex(buildOrphan(t, vals[1], last*2, vals[0]))

	for r := uint64(1); r <= last; r++ {
		dag.AddVertex(buildOrphan(t, strangers[r%3], r, vals[0]))
	}

	if !pendingRounds(dag, vals[1].pubKey)[last*2] {
		t.Error("a flood from strangers evicted a known producer's entry")
	}

	held := 0
	for _, s := range strangers {
		held += len(pendingRounds(dag, s.pubKey))
	}
	if held != maxPendingShareEntries {
		t.Errorf("strangers hold %d entries together, want the share's bound %d", held, maxPendingShareEntries)
	}
}

// TestPendingBuffer_KnownProducerFillsOnlyItsShare has one committee member flood the
// node with low rounds, which are the ones eviction protects. Neither its peers nor a
// producer still waiting to register may lose anything to it.
func TestPendingBuffer_KnownProducerFillsOnlyItsShare(t *testing.T) {
	vals, dag := newPendingDAG(t)
	joiner, malicious := newTestValidator(), vals[3]

	const last = maxPendingShareEntries + 30
	dag.AddVertex(buildOrphan(t, vals[1], last*2, vals[0]))
	dag.AddVertex(buildOrphan(t, joiner, last*2, vals[0]))

	for r := uint64(1); r <= last; r++ {
		dag.AddVertex(buildOrphan(t, malicious, r, vals[0]))
	}

	if !pendingRounds(dag, vals[1].pubKey)[last*2] {
		t.Error("one known producer's flood evicted another's entry")
	}
	if !pendingRounds(dag, joiner.pubKey)[last*2] {
		t.Error("one known producer's flood evicted an unknown producer's entry")
	}
	if held := len(pendingRounds(dag, malicious.pubKey)); held != maxPendingShareEntries {
		t.Errorf("the flooding producer holds %d entries, want the share's bound %d", held, maxPendingShareEntries)
	}
}

// TestPendingBuffer_FullShareKeepsLowestRounds delivers one producer's chain from its
// tip down, without its first vertex, so every arrival is lower than what the full
// share holds. The lowest rounds must stay, complete when the first vertex arrives,
// and the evicted ones must then be accepted when they are delivered again.
func TestPendingBuffer_FullShareKeepsLowestRounds(t *testing.T) {
	vals, dag := newPendingDAG(t)

	const last = maxPendingShareEntries + 30
	chain := [][]byte{buildTestVertexWithParentLinks(t, vals[0], 0, 0, nil)}
	for r := uint64(1); r <= last; r++ {
		parent := parentLink{hash: vertexHashOf(chain[r-1]), producer: vals[0].pubKey}
		chain = append(chain, buildTestVertexWithParentLinks(t, vals[0], r, 0, []parentLink{parent}))
	}

	for r := last; r >= 1; r-- {
		dag.AddVertex(chain[r])
	}

	held := pendingRounds(dag, vals[0].pubKey)
	for r := uint64(1); r <= last; r++ {
		if want := r <= maxPendingShareEntries; held[r] != want {
			t.Fatalf("round %d held = %v, want %v", r, held[r], want)
		}
	}

	dag.AddVertex(chain[0])
	for r := maxPendingShareEntries + 1; r <= last; r++ {
		dag.AddVertex(chain[r])
	}

	for r, data := range chain {
		if !dag.store.has(vertexHashOf(data)) {
			t.Fatalf("round %d never completed", r)
		}
	}
}

// TestPendingBuffer_ShareIsBoundedInBytes pads vertices so that a share overflows by
// size long before it overflows by count.
func TestPendingBuffer_ShareIsBoundedInBytes(t *testing.T) {
	vals, dag := newPendingDAG(t)

	const quarter = maxPendingShareBytes / 4
	for _, round := range []uint64{9, 7, 8, 5, 6} {
		data := append(buildOrphan(t, vals[1], round, vals[0]), make([]byte, quarter)...)
		dag.bufferPendingVertex(vertexHashOf(data), data)
	}

	held := pendingRounds(dag, vals[1].pubKey)
	if len(held) != 3 || !held[5] || !held[6] || !held[7] {
		t.Fatalf("held rounds %v, want the three lowest", held)
	}

	if size := dag.pendingShares.bytes; size > maxPendingShareBytes {
		t.Fatalf("share holds %d bytes, over its bound", size)
	}
}

// TestPendingBuffer_EqualRoundKeepsTheResident fills the strangers' share at a single
// round. With nothing to gain from a swap, the newcomer is the one that goes.
func TestPendingBuffer_EqualRoundKeepsTheResident(t *testing.T) {
	vals, dag := newPendingDAG(t)

	const half = maxPendingShareBytes/2 - 4096
	residents := []testValidator{newTestValidator(), newTestValidator()}
	newcomer := newTestValidator()

	for _, v := range append(residents, newcomer) {
		data := append(buildOrphan(t, v, 5, vals[0]), make([]byte, half)...)
		dag.bufferPendingVertex(vertexHashOf(data), data)
	}

	for _, v := range residents {
		if !pendingRounds(dag, v.pubKey)[5] {
			t.Error("a newcomer displaced a resident of the same round")
		}
	}
	if pendingRounds(dag, newcomer.pubKey)[5] {
		t.Error("the newcomer was kept over the bound")
	}
}

// TestPendingBuffer_RegistrationMovesEntriesToTheirOwnShare fills the strangers' share
// with one joiner's vertices, then registers the joiner. Its entries must follow it
// and leave the strangers' share empty for the next one.
func TestPendingBuffer_RegistrationMovesEntriesToTheirOwnShare(t *testing.T) {
	vals, dag := newPendingDAG(t)
	joiner, stranger := newTestValidator(), newTestValidator()

	for r := uint64(1); r <= maxPendingShareEntries; r++ {
		dag.AddVertex(buildOrphan(t, joiner, r, vals[0]))
	}

	const high = maxPendingShareEntries * 2
	dag.AddVertex(buildOrphan(t, stranger, high, vals[0]))
	if len(pendingRounds(dag, stranger.pubKey)) != 0 {
		t.Fatal("setup: the strangers' share was not full")
	}

	dag.validators.Add(joiner.pubKey, "", [48]byte{})
	dag.AddVertex(buildOrphan(t, stranger, high, vals[0]))

	if !pendingRounds(dag, stranger.pubKey)[high] {
		t.Error("a registered producer's entries still count against the strangers")
	}
	if held := len(pendingRounds(dag, joiner.pubKey)); held != maxPendingShareEntries {
		t.Errorf("the registered producer holds %d entries, want %d", held, maxPendingShareEntries)
	}
}

// TestPendingBuffer_UnknownRoundNeverSizesTheRange buffers a stranger's vertex at the
// far end of the round space. The wait-stall recovery must ask peers for the span up
// to the frontier known producers built, and for no span at all when there is none.
func TestPendingBuffer_UnknownRoundNeverSizesTheRange(t *testing.T) {
	vals, dag := newPendingDAG(t)
	server := &rangeServer{}
	dag.vertexFetcher = server

	stall := func() {
		dag.commitMu.Lock()
		defer dag.commitMu.Unlock()
		dag.onWaitStall(1)
	}

	dag.AddVertex(buildOrphan(t, newTestValidator(), math.MaxUint64-1, vals[0]))
	stall()
	if server.reqRange != nil {
		t.Fatalf("a stranger's round sized the range request: %v", *server.reqRange)
	}

	const frontier = deepGapRangeThreshold * 5
	dag.AddVertex(buildOrphan(t, vals[1], frontier, vals[0]))
	stall()
	if server.reqRange == nil || *server.reqRange != [2]uint64{1, frontier} {
		t.Fatalf("range request = %v, want the span up to the known frontier %d", server.reqRange, frontier)
	}
}

// TestPendingBuffer_RetryStillRunsEveryLaterCheck registers the producer of a vertex
// that claims an epoch its content does not allow. Only the identity and signature
// were proven when it was buffered, so the retry must refuse it and let it go.
func TestPendingBuffer_RetryStillRunsEveryLaterCheck(t *testing.T) {
	vals, dag := newPendingDAG(t)
	ingestRound(t, dag, vals, 0)

	joiner := newTestValidator()
	data := buildTestVertexWithParentLinks(t, joiner, 1, 7, storedLinks(dag, 0))
	dag.AddVertex(data)
	if !pendingRounds(dag, joiner.pubKey)[1] {
		t.Fatal("setup: the unknown producer's vertex was not set aside")
	}

	dag.validators.Add(joiner.pubKey, "", [48]byte{})
	dag.processPendingVertices()

	if dag.store.has(vertexHashOf(data)) {
		t.Error("a vertex of the wrong epoch was stored on retry")
	}
	if len(pendingRounds(dag, joiner.pubKey)) != 0 {
		t.Error("a refused vertex stayed in the buffer")
	}
}
