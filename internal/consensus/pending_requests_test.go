package consensus

import "testing"

// inventedLinks returns links to vertices that exist nowhere, distinct for each tag.
func inventedLinks(tag byte, count int, producer testValidator) []parentLink {
	links := make([]parentLink, count)
	for i := range links {
		links[i] = parentLink{hash: Hash{0xAB, tag, byte(i), byte(i >> 8)}, producer: producer.pubKey}
	}

	return links
}

// TestPendingShares_InventedParentsDelayNobody buffers a vertex with far more invented
// parents than one share may ask for, all lower than the one an honest vertex waits for.
// The first request has to carry the real one, stay bounded, and hold nothing on behalf of
// a stranger.
func TestPendingShares_InventedParentsDelayNobody(t *testing.T) {
	vals, dag := newPendingDAG(t)

	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[3], 2, 0, inventedLinks(1, 100, vals[0])))
	dag.AddVertex(buildTestVertexWithParentLinks(t, newTestValidator(), 2, 0, inventedLinks(2, 100, vals[0])))
	missing := buildOrphan(t, vals[2], 8, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 9, 0, []parentLink{linkTo(missing, vals[2])}))

	asked := dag.pendingMissingParents()
	real := false
	for _, hash := range asked {
		real = real || hash == vertexHashOf(missing)
	}

	if !real {
		t.Error("invented parents kept the real one out of the request")
	}
	if want := maxPendingShareRequests + 1; len(asked) != want {
		t.Errorf("asked for %d parents, want %d", len(asked), want)
	}
}

// busyFetcher is a fetcher that carries a bounded number of requests at once and ignores
// the others. A request nobody can answer holds its place until it times out.
type busyFetcher struct {
	left  map[Hash]int  // left are the ticks each request in flight still has before it times out
	asked map[Hash]bool // asked are the hashes that were ever put in flight
}

const (
	busyFetcherPlaces  = 32 // busyFetcherPlaces is the number of requests in flight at once
	busyFetcherTimeout = 5  // busyFetcherTimeout is the number of ticks a request lasts
)

// FetchVertices puts hashes in flight in the order given, while there is room.
func (f *busyFetcher) FetchVertices(hashes []Hash) {
	for _, hash := range hashes {
		if len(f.left) == busyFetcherPlaces {
			return
		}
		if _, busy := f.left[hash]; !busy {
			f.left[hash] = busyFetcherTimeout
			f.asked[hash] = true
		}
	}
}

// FetchRange ignores the request.
func (f *busyFetcher) FetchRange(from, to uint64) {}

// tick lets time pass, and requests time out.
func (f *busyFetcher) tick() {
	for hash := range f.left {
		if f.left[hash]--; f.left[hash] == 0 {
			delete(f.left, hash)
		}
	}
}

// TestPendingShares_InventedParentsLeaveRoomInTheFetcher has two committee members name
// hundreds of invented parents at round zero, more than the fetcher carries at once. The
// real parent of an honest vertex sits higher, and must still be put in flight soon.
func TestPendingShares_InventedParentsLeaveRoomInTheFetcher(t *testing.T) {
	vals, dag := newPendingDAG(t)
	fetcher := &busyFetcher{left: make(map[Hash]int), asked: make(map[Hash]bool)}
	dag.vertexFetcher = fetcher

	stall := func() {
		dag.requestMissingFrontier(1)
		fetcher.tick()
	}

	for i, v := range vals[2:] {
		dag.AddVertex(buildTestVertexWithParentLinks(t, v, 1, 0, inventedLinks(byte(i), 300, vals[0])))
	}
	for range busyFetcherTimeout + 2 { // every place is taken before the honest vertex comes
		stall()
	}

	missing := buildOrphan(t, vals[0], 8, vals[0])
	dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], 9, 0, []parentLink{linkTo(missing, vals[0])}))

	const bound = 3 * busyFetcherTimeout
	for range bound {
		stall()
	}
	if !fetcher.asked[vertexHashOf(missing)] {
		t.Errorf("invented parents kept the real one out of the fetcher for %d ticks", bound)
	}
}

// TestPendingShares_RequestsTakeTurns gives three shares parents to ask for. Each must
// get its lowest one in before any gets a second, and the first place must rotate.
func TestPendingShares_RequestsTakeTurns(t *testing.T) {
	vals, dag := newPendingDAG(t)
	owner := make(map[Hash]int)

	for i, v := range vals[1:] {
		for round := uint64(1); round <= 3; round++ {
			links := inventedLinks(byte(10*i)+byte(round), 1, vals[0])
			dag.AddVertex(buildTestVertexWithParentLinks(t, v, round+uint64(10*i), 0, links))
			owner[links[0].hash] = i
		}
	}

	first := make(map[int]bool)
	for range vals[1:] {
		asked := dag.pendingMissingParents()
		if len(asked) != 9 {
			t.Fatalf("asked for %d parents, want 9", len(asked))
		}
		for turn := 0; turn < 9; turn += 3 {
			a, b, c := owner[asked[turn]], owner[asked[turn+1]], owner[asked[turn+2]]
			if a == b || b == c || a == c {
				t.Fatalf("turn %d went to shares %d, %d and %d", turn/3, a, b, c)
			}
		}
		first[owner[asked[0]]] = true
	}

	if len(first) != 3 {
		t.Errorf("%d shares were served first over 3 ticks, want each in turn", len(first))
	}
}

// TestPendingShares_RequestsStartFromTheLowestRound waits for more parents than one
// share may ask for, spread over many rounds.
func TestPendingShares_RequestsStartFromTheLowestRound(t *testing.T) {
	vals, dag := newPendingDAG(t)

	want := make(map[Hash]bool)
	for round := uint64(2 * maxPendingShareRequests); round >= 1; round-- {
		links := inventedLinks(byte(round), 1, vals[0])
		dag.AddVertex(buildTestVertexWithParentLinks(t, vals[1], round, 0, links))
		if round <= maxPendingShareRequests {
			want[links[0].hash] = true
		}
	}

	asked := dag.pendingMissingParents()
	if len(asked) != len(want) {
		t.Fatalf("asked for %d parents, want %d", len(asked), len(want))
	}
	for _, hash := range asked {
		if !want[hash] {
			t.Fatal("a higher round was asked for before a lower one")
		}
	}
}
