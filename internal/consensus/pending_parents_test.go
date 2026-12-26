package consensus

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"slices"
	"testing"

	"BluePods/internal/events"
	"BluePods/internal/types"
)

// vertexNaming builds a vertex by author naming the given parents, all by producer.
func vertexNaming(t *testing.T, author testValidator, round uint64, producer Hash, parents ...Hash) []byte {
	t.Helper()

	links := make([]parentLink, len(parents))
	for i, parent := range parents {
		links[i] = parentLink{hash: parent, producer: producer}
	}

	return buildTestVertexWithParentLinks(t, author, round, 0, links)
}

// inventVertices makes the node hold count vertices, each by the author drawn for it. They
// name many parents of producer that do not exist, along with the given ones.
func inventVertices(t *testing.T, dag *DAG, author func() testValidator, producer Hash, count int, along ...Hash) {
	t.Helper()

	const parentsEach = 50

	for i := range count {
		parents := make([]Hash, parentsEach)
		for j := range parents {
			parents[j] = Hash{0xEE}
			binary.LittleEndian.PutUint64(parents[j][1:], uint64(i*parentsEach+j))
		}

		dag.AddVertex(vertexNaming(t, author(), 1, producer, append(parents, along...)...))
	}

	if len(dag.pendingVertices) != count {
		t.Fatalf("%d vertices held, want %d", len(dag.pendingVertices), count)
	}
}

// TestPendingMissingParents_NobodyKeepsAParentOut has one honest vertex miss its parent
// while many others name parents nobody has. Only the first names listed are asked for at
// once, so the real one must be among them whoever wrote the others.
func TestPendingMissingParents_NobodyKeepsAParentOut(t *testing.T) {
	validators, vs := newTestValidatorSet(4)
	dishonest := func() testValidator { return validators[3] }
	lost := Hash{0xAA}

	for name, tc := range map[string]struct {
		author func() testValidator // author writes each vertex naming parents nobody has
		along  []Hash               // along lists the real parents they name as well
	}{
		"strangers":                            {author: newTestValidator},
		"a validator":                          {author: dishonest},
		"a validator naming the lost one also": {dishonest, []Hash{lost}},
	} {
		t.Run(name, func(t *testing.T) {
			dag := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithListenerMode())
			defer dag.Close()

			inventVertices(t, dag, tc.author, validators[2].pubKey, 40, tc.along...)
			dag.AddVertex(vertexNaming(t, validators[1], 1, validators[2].pubKey, lost))

			// The order is drawn again at each call.
			for range 50 {
				if at := slices.Index(dag.pendingMissingParents(), lost); at < 0 || at >= vs.Len() {
					t.Fatalf("the lost parent is number %d on the list, want one of the first %d", at, vs.Len())
				}
			}
		})
	}
}

// TestRequestMissingFrontier_StoredNamesTakeTurns has a validator store vertices naming a
// real parent and many invented ones, whose producers nobody knows: a stored vertex may
// name those. A vertex that waits for its parent must still get its turn.
func TestRequestMissingFrontier_StoredNamesTakeTurns(t *testing.T) {
	validators, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithListenerMode())
	defer dag.Close()

	first := vertexNaming(t, validators[2], 0, Hash{})
	dag.AddVertex(first)

	links := []parentLink{{hash: hashFrom(types.GetRootAsVertex(first, 0).HashBytes()), producer: validators[2].pubKey}}
	for i := range 1000 {
		invented := parentLink{hash: Hash{0xEE}, producer: Hash{0xEE}}
		binary.LittleEndian.PutUint64(invented.hash[1:], uint64(i))
		links = append(links, invented)
	}
	if !dag.AddVertex(buildTestVertexWithParentLinks(t, validators[3], 1, 0, links)) {
		t.Fatal("the vertex naming invented parents was not stored: the test proves nothing")
	}

	lost := Hash{0xAA}
	dag.AddVertex(vertexNaming(t, validators[1], 1, validators[2].pubKey, lost))

	fetcher := &stubFetcher{}
	dag.commitMu.Lock()
	dag.vertexFetcher = fetcher
	dag.requestMissingFrontier(0)
	dag.vertexFetcher = nil
	dag.commitMu.Unlock()

	if asked := fetcher.last(); len(asked) != 1001 || slices.Index(asked, lost) >= 2*vs.Len() {
		t.Fatalf("%d parents asked for, the lost one is number %d", len(asked), slices.Index(asked, lost))
	}
}

// TestPendingMissingParents_ListsEachOnce checks every parent the held vertices wait for
// is listed, once, and none that is held or stored already.
func TestPendingMissingParents_ListsEachOnce(t *testing.T) {
	validators, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithListenerMode())
	defer dag.Close()

	if missing := dag.pendingMissingParents(); len(missing) != 0 {
		t.Fatalf("nothing is held and %d parents are missing", len(missing))
	}

	producer := validators[0].pubKey
	stored := vertexNaming(t, validators[0], 0, producer)
	held := vertexNaming(t, validators[1], 1, producer, Hash{1}, Hash{2})
	hashOf := func(vertex []byte) Hash { return hashFrom(types.GetRootAsVertex(vertex, 0).HashBytes()) }

	for _, vertex := range [][]byte{
		stored,
		held,
		vertexNaming(t, validators[2], 1, producer, Hash{2}, Hash{3}, hashOf(stored)),
		vertexNaming(t, validators[1], 2, producer, hashOf(held), Hash{4}),
	} {
		dag.AddVertex(vertex)
	}

	missing := dag.pendingMissingParents()
	slices.SortFunc(missing, func(a, b Hash) int { return bytes.Compare(a[:], b[:]) })

	if want := []Hash{{1}, {2}, {3}, {4}}; !slices.Equal(missing, want) {
		t.Fatalf("missing parents = %x, want %x", missing, want)
	}
}

// TestAddVertex_RefusesABorrowedHash has a stranger send a vertex declaring the hash of a
// vertex the node misses. Held, it would pass for the missing one, which the node would
// then never ask for.
func TestAddVertex_RefusesABorrowedHash(t *testing.T) {
	validators, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 1, validators[0].privKey, nil, WithListenerMode())
	defer dag.Close()

	lost := Hash{0xAA}
	borrowed := vertexNaming(t, newTestValidator(), 1, validators[2].pubKey, Hash{1})
	own := bytes.Clone(types.GetRootAsVertex(borrowed, 0).HashBytes())
	borrowed = bytes.Replace(borrowed, own, lost[:], 1)

	logs := captureEvents(t)
	if dag.AddVertex(borrowed) || len(dag.pendingVertices) != 0 {
		t.Fatal("a vertex declaring the hash of another was kept")
	}
	if rejected := eventsNamed(t, logs, events.EvVertexRejected); len(rejected) != 1 || rejected[0]["reason"] != "bad_signature" {
		t.Fatalf("want one rejection as bad_signature, got %v", rejected)
	}

	dag.AddVertex(vertexNaming(t, validators[1], 1, validators[2].pubKey, lost))
	if missing := dag.pendingMissingParents(); !slices.Equal(missing, []Hash{lost}) {
		t.Fatalf("missing parents = %x, want the lost one", missing)
	}
}

// TestDecodeEpochAccumulators_ReservesNothingOnACount gives each decoder of a snapshot's
// epoch state a few bytes that announce a million records.
func TestDecodeEpochAccumulators_ReservesNothingOnACount(t *testing.T) {
	announced := binary.BigEndian.AppendUint32(nil, 1<<20)

	for name, decode := range map[string]func([]byte) bool{
		"fees":     func(data []byte) bool { return decodeEpochFees(data) == nil },
		"rounds":   func(data []byte) bool { return decodePerEpochCounters(data) == nil },
		"counters": func(data []byte) bool { return decodeCounterSet(data) == nil },
		"hashes":   func(data []byte) bool { return decodeHashList(data) == nil },
		"members":  func(data []byte) bool { return decodeMemberSet(data) == nil },
	} {
		t.Run(name, func(t *testing.T) {
			var before, after runtime.MemStats

			runtime.ReadMemStats(&before)
			empty := decode(announced)
			runtime.ReadMemStats(&after)

			if !empty {
				t.Error("records were read out of a count alone")
			}
			if spent := after.TotalAlloc - before.TotalAlloc; spent > 64<<10 {
				t.Errorf("%d bytes made the node reserve %d", len(announced), spent)
			}
		})
	}
}
