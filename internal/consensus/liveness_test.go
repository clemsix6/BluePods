package consensus

import "testing"

// TestLiveness_OneRoundCountsOnce checks two vertices of one producer and round earn
// one round, whether the same batch commits them or two do, and that another round or
// another producer still counts.
func TestLiveness_OneRoundCountsOnce(t *testing.T) {
	dag, _, vals := rewardsDAG(t, []uint64{100, 100})
	producer := vals[1]
	vertex := func(v testValidator, round uint64, salt byte) Hash {
		return addDagVertex(t, dag, v, round, []Hash{{salt}})
	}

	dag.applyBatch(7, []Hash{vertex(producer, 6, 1), vertex(producer, 7, 1), vertex(producer, 7, 2)})
	dag.applyBatch(8, []Hash{vertex(producer, 7, 3), vertex(vals[0], 7, 1)})

	if got := dag.epochRoundsProduced[0][producer.pubKey]; got != 2 {
		t.Errorf("two rounds produced, %d credited", got)
	}
	if got := dag.epochRoundsProduced[0][vals[0].pubKey]; got != 1 {
		t.Errorf("one round produced by the other validator, %d credited", got)
	}
}

// TestLiveness_SecondVertexAfterRestartOrSync checks the second vertex of a round adds
// nothing on a node that was restarted, or synced from a snapshot, between the two: its
// count must stay the one of its peers.
func TestLiveness_SecondVertexAfterRestartOrSync(t *testing.T) {
	db := newTestStorage(t)
	vals, vs := newTestValidatorSet(2)
	source := New(db, vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	source.applyBatch(7, []Hash{addDagVertex(t, source, vals[1], 7, []Hash{{0x01}})})
	source.round.Store(7)

	cut := source.ExportConsistentCut(100)
	cut.DBSnapshot.Close()
	if err := db.SetBatch(source.accumulatorKVs()); err != nil {
		t.Fatal(err)
	}
	source.Close()

	_, restartedSet := reuseSet(vals)
	restarted := New(db, restartedSet, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10), WithListenerMode())
	t.Cleanup(func() { restarted.Close() })
	_, joinerSet := reuseSet(vals)
	joiner := New(newTestStorage(t), joinerSet, nil, testSystemPod, 0, vals[0].privKey, nil, WithEpochLength(10),
		WithListenerMode(), WithImportData(cut.Vertices, nil), WithSyncedRegimeState(cut.Regime))
	t.Cleanup(func() { joiner.Close() })

	for name, dag := range map[string]*DAG{"restarted": restarted, "joiner": joiner} {
		dag.applyBatch(8, []Hash{addDagVertex(t, dag, vals[1], 7, []Hash{{0x02}})})
		if got := dag.epochRoundsProduced[0][vals[1].pubKey]; got != 1 {
			t.Errorf("%s node: one round produced, %d credited", name, got)
		}
	}
}
