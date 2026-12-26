package consensus

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"maps"
	"slices"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// underNames references one object once per name, by its ID beside that name. An
// empty name gives the ordinary reference by ID.
func underNames(id Hash, names ...string) []genesis.ObjectRefData {
	refs := make([]genesis.ObjectRefData, len(names))
	for i, name := range names {
		refs[i] = genesis.ObjectRefData{ID: id, Version: 1, Domain: name}
	}

	return refs
}

// madeUpNames returns count distinct names nobody registered.
func madeUpNames(count int) []string {
	names := make([]string, count)
	for i := range names {
		names[i] = fmt.Sprintf("name-%d", i)
	}

	return names
}

// TestDoubleReference_CreatesNothing names one object several times by writing a
// made-up domain name beside its ID. A pod handed the same coin twice adds its
// balance twice, and the second copy of a replicated object answers to no proof.
// Every node must refuse the transaction for free, write nothing, and still let the
// owner use the same objects afterwards.
func TestDoubleReference_CreatesNothing(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	second := Hash{0xA6}
	into, twice := refAt(second, 1), refAt(f.target, 1)
	amount := binary.LittleEndian.AppendUint64(nil, 5000)

	for name, tx := range map[string]rigTx{
		"coin by its ID, then beside a name": {fn: "merge", mutable: slices.Concat(into, underNames(f.coin, "", "a"))},
		"coin beside two names":              {fn: "merge", mutable: slices.Concat(into, underNames(f.coin, "a", "b"))},
		"coin beside as many as fit":         {fn: "merge", mutable: slices.Concat(into, underNames(f.coin, madeUpNames(38)...))},
		"coin beside one name":               {fn: "merge", mutable: slices.Concat(into, underNames(f.coin, "a"))},
		"coin read again beside a name":      {fn: "merge", mutable: slices.Concat(into, refAt(f.coin, 1)), read: underNames(f.coin, "a")},
		"bonded coin":                        {fn: "bond", args: amount, mutable: underNames(f.coin, "", "a")},
		"second copy nobody signed": {fn: "merge", mutable: slices.Concat(into, twice, underNames(f.target, "a")),
			objects: [][]byte{f.body, f.unproven}, proofs: genuineProofs(f.body, f.body)},
	} {
		t.Run(name, func(t *testing.T) {
			for _, holds := range []bool{true, false} {
				rig := f.rig(t, holds)
				rig.fund(second, owner, 500_000)

				tx.key, tx.gasCoin = key, f.gas[:]
				before := rig.stored(t)

				if verdict := rig.commit(t, rig.sign(tx)); verdict.Success || verdict.Reason != FailOps {
					t.Errorf("holder=%v: want the shape refused, got %+v", holds, verdict)
				}
				if !maps.Equal(rig.stored(t), before) {
					t.Errorf("holder=%v: a refused transaction changed the stored state", holds)
				}
				f.requireUntouched(t, rig, holds)

				honest := rigTx{key: key, gasCoin: f.gas[:], fn: "merge", mutable: slices.Concat(into, refAt(f.coin, 1))}
				if verdict := rig.commit(t, rig.sign(honest)); !verdict.Success {
					t.Fatalf("holder=%v: the owner cannot merge the coins afterwards: %+v", holds, verdict)
				}
				if balance := rigBalance(t, rig, second); balance != 1_000_000 {
					t.Errorf("holder=%v: merging two coins of 500000 gives %d", holds, balance)
				}
			}
		})
	}
}

// TestDoubleReference_RelayCannotAddAnID relays a transaction its sender signed with a
// reference by name alone, after writing a zero ID beside the name. The signed body
// leaves a zero ID out, so the signature still holds: accepted as it is, the
// transaction would name an object that does not exist, and its sender would pay for
// it and lose the transaction. It must be refused for free and leave the original free
// to commit.
func TestDoubleReference_RelayCannotAddAnID(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	mark := Hash(bytes.Repeat([]byte{0xC7}, 32))
	named := func(id Hash) []genesis.ObjectRefData {
		return append(refAt(f.coin, 1), genesis.ObjectRefData{ID: id, Domain: "shared.name"})
	}
	tx := rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: f.gas[:], mutable: named(Hash{})}

	for _, holds := range []bool{true, false} {
		rig := f.rig(t, holds)

		relayed := tx
		relayed.relayed = named(mark)
		tampered := rig.sign(relayed)
		if count := bytes.Count(tampered, mark[:]); count != 1 {
			t.Fatalf("the relayed ID appears %d times in the transaction, want 1", count)
		}
		tampered = bytes.Replace(tampered, mark[:], make([]byte, len(mark)), 1)

		if verdict := rig.commit(t, tampered); verdict.Success || verdict.Reason != FailOps {
			t.Errorf("holder=%v: want the shape refused, got %+v", holds, verdict)
		}
		f.requireUntouched(t, rig, holds)

		if verdict := rig.commit(t, rig.sign(tx)); !verdict.Success {
			t.Errorf("holder=%v: the transaction its sender signed is refused: %+v", holds, verdict)
		}
	}
}

// TestProofFlood_NoSignatureIsChecked puts wrappers stuffed with proofs in one vertex
// with a forged one and an honest one. A repeated entry weighs a few bytes and a
// signature check costs a millisecond, so a transaction that is bound to be refused
// must be refused before any of its signatures is checked. The forged one in between
// proves each verdict still reaches its own transaction.
func TestProofFlood_NoSignatureIsChecked(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)
	rig := f.rig(t, true)

	checked := 0
	rig.dag.SetATXProofBatchVerifier(func(atxs []*types.AttestedTransaction, round uint64) []error {
		errs := make([]error, len(atxs))
		for i, atx := range atxs {
			checked += atx.ProofsLength()
			errs[i] = verifyRigProofs(atx, round)
		}
		return errs
	})

	const flood = 50
	write := rigTx{key: key, fn: "set_object", args: append(bytes.Clone(f.target[:]), borshBytes("after")...),
		gasCoin: f.gas[:], mutable: refAt(f.target, 1), objects: [][]byte{f.body}}

	proofs, refs, copies, forged := write, write, write, write
	proofs.proofs = slices.Repeat(genuineProofs(f.body), flood)
	refs.proofs, refs.mutable = proofs.proofs, slices.Repeat(write.mutable, flood)
	copies.objects, copies.proofs = slices.Repeat(write.objects, flood), genuineProofs(f.body)
	forged.objects, forged.proofs = [][]byte{f.unproven}, genuineProofs(f.body)

	data := rig.dag.buildVertex(1, nil, [][]byte{rig.sign(proofs), rig.sign(refs), rig.sign(copies), rig.sign(forged), rig.sign(write)})
	vertex := types.GetRootAsVertex(data, 0)
	hash := Hash(vertex.HashBytes())
	rig.dag.store.add(data, hash, 1, extractProducer(vertex))
	rig.dag.processTransactions(vertex, hash, 1, rig.dag.verifyRoundProofs(1, []Hash{hash}))

	for _, want := range []CommittedTx{{Reason: FailAuth}, {Reason: FailOps}, {Reason: FailAuth}, {Reason: FailAuth}, {Success: true}} {
		select {
		case got := <-rig.dag.Committed():
			if got.Success != want.Success || got.Reason != want.Reason {
				t.Errorf("got success=%v reason=%v, want success=%v reason=%v", got.Success, got.Reason, want.Success, want.Reason)
			}
		default:
			t.Error("a transaction is missing its verdict: another one took its place")
		}
	}

	if checked != 2 {
		t.Errorf("%d signatures were checked, want only the forged and the honest one", checked)
	}
}
