package consensus

import (
	"bytes"
	"testing"
)

// openHolding returns an engine that listens over db, once it has taken the given
// vertices as a snapshot brings them.
func openHolding(t *testing.T, s *store, entries ...VertexEntry) *DAG {
	t.Helper()

	_, founders := newTestValidatorSet(1)
	dag := New(s.db, founders, nil, testSystemPod, 0, newTestValidator().privKey, nil,
		WithListenerMode(), WithDeferredStart(), WithImportData(entries, nil))
	t.Cleanup(func() { dag.Close() })

	return dag
}

// TestLastVertexOf looks for the last vertex of producers in a long history, received out
// of order, in the engine that received it and in one restarted over the same data.
func TestLastVertexOf(t *testing.T) {
	steady, stopped, equivocator, unknown := newTestValidator(), newTestValidator(), newTestValidator(), newTestValidator()
	s := newStore(newTestStorage(t))
	add := func(v testValidator, round uint64, parents ...Hash) []byte {
		data, hash := buildRoundVertex(t, v, round, parents)
		if !s.add(data, hash, round, v.pubKey) {
			t.Fatal("fixture: vertex not stored")
		}

		return data
	}

	lastOfStopped := add(stopped, 5)
	add(stopped, 0)
	last := add(steady, 700)
	for round := range uint64(700) {
		add(steady, round)
	}
	add(equivocator, 8)
	twins := [][]byte{add(equivocator, 9), add(equivocator, 9, Hash{1}), add(equivocator, 9, Hash{2})}

	for name, dag := range map[string]*DAG{"as received": {store: s}, "after a restart": openHolding(t, s)} {
		t.Run(name, func(t *testing.T) {
			if !bytes.Equal(dag.LastVertexOf(steady.pubKey), last) {
				t.Error("not the last vertex of the producer that goes on")
			}
			if !bytes.Equal(dag.LastVertexOf(stopped.pubKey), lastOfStopped) {
				t.Error("not the last vertex of the producer that stopped")
			}
			if got := dag.LastVertexOf(unknown.pubKey); got != nil {
				t.Errorf("an unknown producer has a vertex: %x", got)
			}

			got := dag.LastVertexOf(equivocator.pubKey)
			if !bytes.Equal(got, twins[0]) && !bytes.Equal(got, twins[1]) && !bytes.Equal(got, twins[2]) {
				t.Error("not one of the vertices of the last round of an equivocator")
			}
		})
	}
}

// TestLastVertexOf_FirstRound tells a producer whose only vertex is at round 0 from one
// that has none.
func TestLastVertexOf_FirstRound(t *testing.T) {
	v := newTestValidator()
	dag := &DAG{store: newStore(newTestStorage(t))}
	if dag.LastVertexOf(v.pubKey) != nil {
		t.Fatal("an empty store holds a vertex")
	}

	data, hash := buildRoundVertex(t, v, 0, nil)
	dag.store.add(data, hash, 0, v.pubKey)
	if !bytes.Equal(dag.LastVertexOf(v.pubKey), data) {
		t.Error("the vertex of round 0 is not found")
	}
}

// TestLowestRound reads where the history of a node begins: nowhere, at round 0, or
// where the snapshot it joined on does. An older vertex received since does not lower it:
// a founder that starts late sends its first one to everybody, and a node that joined
// would then pass for one that has been there from the start.
func TestLowestRound(t *testing.T) {
	v := newTestValidator()
	s := newStore(newTestStorage(t))
	require := func(name string, dag *DAG, want uint64, wantHeld bool) {
		t.Helper()
		if round, held := dag.LowestRound(); round != want || held != wantHeld {
			t.Errorf("%s: round %d, held %v, want %d, %v", name, round, held, want, wantHeld)
		}
	}
	require("empty", &DAG{store: s}, 0, false)

	first, _ := buildRoundVertex(t, v, 40, nil)
	second, _ := buildRoundVertex(t, v, 41, nil)
	require("joined on a snapshot", openHolding(t, s, VertexEntry{Round: 41, Data: second}, VertexEntry{Round: 40, Data: first}), 40, true)
	require("restarted", openHolding(t, newStore(s.db)), 40, true)

	origin, hash := buildRoundVertex(t, v, 0, nil)
	s = newStore(s.db)
	s.add(origin, hash, 0, v.pubKey)
	require("received an older vertex", &DAG{store: s}, 40, true)
	require("restarted with it", openHolding(t, newStore(s.db)), 40, true)

	whole := newStore(newTestStorage(t))
	whole.add(origin, hash, 0, v.pubKey)
	require("holds round 0", &DAG{store: whole}, 0, true)
	require("joined on a snapshot from round 0", openHolding(t, newStore(newTestStorage(t)), VertexEntry{Round: 0, Data: origin}), 0, true)
}
