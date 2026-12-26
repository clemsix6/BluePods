package consensus

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"BluePods/internal/types"
)

// copiesFixture is a node that counts the checks it makes, and a transaction that
// overwrites a replicated object.
type copiesFixture struct {
	attachedFixture

	rig        *commitRig // rig is the node
	write      rigTx      // write is the transaction the tests send several copies of
	proofs     int        // proofs counts the attested transactions whose proofs were checked
	signatures int        // signatures counts the transactions whose signatures were checked
	round      uint64     // round is the round of the last vertex built, so that no two are alike
}

// newCopiesFixture builds the node and the transaction.
func newCopiesFixture(t *testing.T) *copiesFixture {
	key, owner := newAccount(t)
	f := &copiesFixture{attachedFixture: newAttachedFixture(owner)}
	f.rig = f.attachedFixture.rig(t, true)
	f.write = rigTx{key: key, fn: "set_object", args: append(bytes.Clone(f.target[:]), borshBytes("after")...),
		gasCoin: f.gas[:], mutable: refAt(f.target, 1), objects: [][]byte{f.body}}

	f.rig.dag.SetATXProofBatchVerifier(func(atxs []*types.AttestedTransaction, round uint64) []error {
		errs := make([]error, len(atxs))
		for i, atx := range atxs {
			f.proofs++
			errs[i] = verifyRigProofs(atx, round)
		}
		return errs
	})

	verify := f.rig.dag.verifyTxAuth
	f.rig.dag.verifyTxAuth = func(tx *types.Transaction) error {
		f.signatures++
		return verify(tx)
	}

	return f
}

// checkEpochToo makes the node refuse proofs collected in another epoch than the first, as
// the verifier of a running node does.
func (f *copiesFixture) checkEpochToo() {
	f.rig.dag.SetATXProofBatchVerifier(func(atxs []*types.AttestedTransaction, round uint64) []error {
		errs := make([]error, len(atxs))
		for i, atx := range atxs {
			if errs[i] = verifyRigProofs(atx, round); atx.AttestationEpoch() != 0 {
				errs[i] = errors.New("proofs of another epoch")
			}
		}
		return errs
	})
}

// commit applies one batch in which each transaction arrives in a vertex of its own, and
// returns the verdicts it gave. A copy that is skipped gives none.
func (f *copiesFixture) commit(txs ...[]byte) []CommittedTx {
	dag := f.rig.dag

	batch := make([]Hash, len(txs))
	for i, tx := range txs {
		f.round++
		data := dag.buildVertex(f.round, nil, [][]byte{tx})
		vertex := types.GetRootAsVertex(data, 0)
		batch[i] = Hash(vertex.HashBytes())
		dag.store.add(data, batch[i], f.round, extractProducer(vertex))
	}

	dag.commitMu.Lock()
	dag.applyBatch(f.round, batch)
	dag.commitMu.Unlock()

	var verdicts []CommittedTx
	for {
		select {
		case verdict := <-dag.Committed():
			verdicts = append(verdicts, verdict)
		default:
			return verdicts
		}
	}
}

// TestCopies_AreCheckedOnce has several producers include the same transaction, in one
// batch then in a later one. Checking proofs and signatures is most of what a
// transaction costs, and every producer that receives one includes it: a node that
// checked each copy would pay for the size of the validator set.
func TestCopies_AreCheckedOnce(t *testing.T) {
	f := newCopiesFixture(t)
	tx := f.rig.sign(f.write)

	if verdicts := f.commit(tx, tx, tx); len(verdicts) != 1 || !verdicts[0].Success {
		t.Fatalf("want one success, got %+v", verdicts)
	}
	if verdicts := f.commit(tx, tx); len(verdicts) != 0 {
		t.Errorf("a later copy gave a verdict: %+v", verdicts)
	}

	if f.proofs != 1 || f.signatures != 1 {
		t.Errorf("proofs checked %d times and signatures %d times, want once each", f.proofs, f.signatures)
	}
	if version := f.rig.bodyVersion(t, f.target); version != 2 {
		t.Errorf("the object is at version %d, want 2: it was written once", version)
	}
}

// TestCopies_AForgedWrapperJudgesOnlyItself mixes copies of one transaction, wrapped with
// a genuine object or with one nobody attested. The wrapper is not signed, so anyone can
// send the forged ones: they must neither condemn the genuine one nor pass thanks to it.
func TestCopies_AForgedWrapperJudgesOnlyItself(t *testing.T) {
	f := newCopiesFixture(t)
	forged := f.write
	forged.objects, forged.proofs = [][]byte{f.unproven}, genuineProofs(f.body)
	bad, good := f.rig.sign(forged), f.rig.sign(f.write)

	verdicts := f.commit(bad, bad, good, bad, good)

	want := []FailReason{FailAuth, FailAuth, FailNone}
	if len(verdicts) != len(want) {
		t.Fatalf("want %d verdicts, got %+v", len(want), verdicts)
	}
	for i, reason := range want {
		if verdicts[i].Reason != reason || verdicts[i].Success != (reason == FailNone) {
			t.Errorf("verdict %d: want reason %v, got %+v", i, reason, verdicts[i])
		}
	}
	if f.proofs != 2 {
		t.Errorf("proofs checked %d times, want once for each of the two wrappers", f.proofs)
	}
}

// TestCopies_AnyChangeToTheWrapperIsAnotherContent commits a genuine transaction beside a
// copy that differs by one field of its wrapper. If a field did not count when copies are
// recognized, one would get the verdict of the other: anyone could then have a genuine
// transaction refused, or a forged proof accepted.
func TestCopies_AnyChangeToTheWrapperIsAnotherContent(t *testing.T) {
	changes := map[string]func(*copiesFixture, *rigTx){
		"signature of a proof": func(f *copiesFixture, tx *rigTx) {
			tx.proofs = []rigProof{{id: f.target, signed: f.unproven}}
		},
		"object of a proof": func(f *copiesFixture, tx *rigTx) {
			tx.proofs = []rigProof{{id: f.other, signed: f.body}}
		},
		"attestation epoch": func(_ *copiesFixture, tx *rigTx) { tx.epoch++ },
		"attached content": func(f *copiesFixture, tx *rigTx) {
			tx.objects, tx.proofs = [][]byte{f.unproven}, genuineProofs(f.body)
		},
		"attached deposit": func(f *copiesFixture, tx *rigTx) {
			richer := types.GetRootAsObject(f.body, 0).UnPack()
			richer.Fees++
			tx.objects, tx.proofs = [][]byte{richer.Encode()}, genuineProofs(f.body)
		},
	}

	for name, change := range changes {
		for _, forgedFirst := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, forged first %v", name, forgedFirst), func(t *testing.T) {
				f := newCopiesFixture(t)
				f.checkEpochToo()

				tx := f.write
				change(f, &tx)
				forged, good := f.rig.sign(tx), f.rig.sign(f.write)

				if !forgedFirst {
					if verdicts := f.commit(good, forged); len(verdicts) != 1 || !verdicts[0].Success {
						t.Errorf("want one success, got %+v", verdicts)
					}
					return
				}

				verdicts := f.commit(forged, good)
				if len(verdicts) != 2 || verdicts[0].Reason != FailAuth || !verdicts[1].Success {
					t.Errorf("want a refusal then a success, got %+v", verdicts)
				}
			})
		}
	}
}

// TestCopies_ProofsTheParallelPassMissed runs a batch with verdicts that lack the one of a
// transaction. Its proofs are then checked at its turn, never taken as valid.
func TestCopies_ProofsTheParallelPassMissed(t *testing.T) {
	f := newCopiesFixture(t)
	onTheSpot := 0
	f.rig.dag.SetATXProofVerifier(func(atx *types.AttestedTransaction, round uint64) error {
		onTheSpot++
		return verifyRigProofs(atx, round)
	})
	good := f.rig.sign(f.write)
	tx := f.write
	tx.proofs = []rigProof{{id: f.target, signed: f.unproven}}
	forged := f.rig.sign(tx)

	if err := f.rig.dag.proofVerdict(types.GetRootAsAttestedTransaction(forged, 0), 1, nil); err == nil {
		t.Error("a forged proof that nobody checked was accepted")
	}
	if err := f.rig.dag.proofVerdict(types.GetRootAsAttestedTransaction(good, 0), 1, nil); err != nil {
		t.Errorf("a genuine proof was refused: %v", err)
	}
	if onTheSpot != 2 {
		t.Fatalf("%d checks at their turn, want one for each transaction", onTheSpot)
	}

	if verdicts := f.commit(good, good); len(verdicts) != 1 || !verdicts[0].Success {
		t.Errorf("want one success, got %+v", verdicts)
	}
	if onTheSpot != 2 {
		t.Error("proofs the parallel pass had checked were checked again")
	}
}

// TestCopies_AStolenHashNeitherBlocksNorPasses sends a transaction under the hash of
// another one. Before the real one commits, it must not take its place. After, it is
// skipped on the hash alone, so it must have no effect.
func TestCopies_AStolenHashNeitherBlocksNorPasses(t *testing.T) {
	f := newCopiesFixture(t)
	thief := f.write
	thief.relayed, thief.objects = refAt(f.other, 1), [][]byte{f.otherBody}
	stolen, real := f.rig.sign(thief), f.rig.sign(f.write)

	verdicts := f.commit(stolen, real, stolen)
	if len(verdicts) != 2 || verdicts[0].Reason != FailAuth || !verdicts[1].Success {
		t.Fatalf("want a refusal then a success, got %+v", verdicts)
	}
	if verdicts := f.commit(stolen); len(verdicts) != 0 {
		t.Errorf("the stolen hash gave a verdict: %+v", verdicts)
	}

	if target, other := f.rig.bodyVersion(t, f.target), f.rig.bodyVersion(t, f.other); target != 2 || other != 1 {
		t.Errorf("the objects are at versions %d and %d, want 2 and 1", target, other)
	}
}
