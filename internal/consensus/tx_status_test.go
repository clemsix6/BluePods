package consensus

import (
	"bytes"
	"encoding/binary"
	"math"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// statusCase is one way out of the commit path.
type statusCase struct {
	name   string   // name says how the transaction ends
	tx     rigTx    // tx is the transaction, sent by the fixture's owner
	reason string   // reason is the one its event publishes, on a holder
	status txStatus // status is what the node must remember, zero for nothing
}

// strangerCoin is a coin the fixture's owner does not own.
var strangerCoin = Hash{0xAB}

// parentCoin is a coin of the fixture's owner that has a child.
var parentCoin = Hash{0xAC}

// statusRig builds the state every status case starts from.
func (f attachedFixture) statusRig(t *testing.T, holds bool) *commitRig {
	t.Helper()

	rig := f.rig(t, holds)
	rig.fund(strangerCoin, Hash{0xBB}, 500_000)
	rig.fund(parentCoin, f.owner, 500_000)
	rig.parentedBy(parentCoin)

	return rig
}

// forgottenCases lists the ways out that remember nothing.
func (f attachedFixture) forgottenCases() []statusCase {
	set := rigTx{fn: "set_object", args: overwriteArgs(f.target), mutable: refAt(f.target, 1), objects: [][]byte{f.body}}

	overfull, unproven, altered, late, unattached := set, set, set, set, set
	overfull.objects = [][]byte{f.body, f.body}
	unproven.objects, unproven.proofs = [][]byte{f.unproven}, genuineProofs(f.body)
	altered.relayed = refAt(f.target, 0)
	late.terms = genesis.Terms{ValidUntil: genesis.MaxTxLifetime + 1}
	unattached.objects = nil

	return []statusCase{
		{"malformed shape", rigTx{reps: []uint16{0}, ops: []genesis.DeclaredOp{reparentTo(f.coin, f.owner)}}, "malformed_shape", 0},
		{"overfull wrapper", overfull, "proof_failed", 0},
		{"proof of other bytes", unproven, "proof_failed", 0},
		{"references nobody signed", altered, "authenticity_failed", 0},
		{"last epoch too far", late, "valid_until_too_far", 0},
		{"named object left out", unattached, "proof_failed", 0},
	}
}

// refusedCases lists the ways out of a transaction refused before any execution.
func (f attachedFixture) refusedCases() []statusCase {
	split := func(coin Hash, version uint64) rigTx {
		return rigTx{fn: "split", args: splitArgs(1, f.owner), reps: []uint16{0}, mutable: refAt(coin, version)}
	}
	poor := split(f.coin, 1)
	poor.gasCoin = strangerCoin[:]
	deletion := rigTx{fn: "set_object", args: overwriteArgs(f.target), mutable: refAt(f.target, 1), objects: [][]byte{f.body}, deleted: f.target[:]}

	return []statusCase{
		{"stale version", split(f.coin, 7), "version_conflict", statusRefused},
		{"gas coin of someone else", poor, "fee_rejected", statusRefused},
		{"operation on a coin of someone else", rigTx{mutable: refAt(strangerCoin, 1),
			ops: []genesis.DeclaredOp{reparentTo(strangerCoin, f.owner)}}, "declared_ops", statusRefused},
		{"coin of someone else", split(strangerCoin, 1), "ownership", statusRefused},
		{"deletion of a parent", rigTx{fn: "merge", reps: []uint16{0}, mutable: refAt(parentCoin, 1), deleted: parentCoin[:]},
			"delete_has_children", statusRefused},
		{"deletion only holders would see", deletion, "delete_not_global", statusRefused},
		{"registration without arguments", rigTx{fn: "register_validator", reps: []uint16{0}}, "malformed_args", statusRefused},
		{"bond above the balance", rigTx{fn: "bond", args: binary.LittleEndian.AppendUint64(nil, 1<<40), mutable: refAt(f.coin, 1)},
			"stake_rejected", statusRefused},
	}
}

// executedCases lists the ways out of a transaction nothing refused.
func (f attachedFixture) executedCases() []statusCase {
	object := [][]byte{f.body}
	beside := append(refAt(f.coin, 1), refAt(f.target, 1)...)

	return []statusCase{
		{"declared operation", rigTx{mutable: refAt(f.coin, 1), ops: []genesis.DeclaredOp{reparentTo(f.coin, Hash{0xBB})}}, "", statusSucceeded},
		{"declared operation on a replicated object", rigTx{mutable: refAt(f.target, 1), objects: object,
			ops: []genesis.DeclaredOp{reparentTo(f.target, Hash{0xBB})}}, "", statusSucceeded},
		{"payment", rigTx{fn: "split", args: splitArgs(1, f.owner), reps: []uint16{0}, mutable: refAt(f.coin, 1)}, "", statusSucceeded},
		{"creation of a replicated object", rigTx{fn: "create_object", args: createArgs(f.owner, 3, "body"), reps: []uint16{3}}, "", statusSucceeded},
		{"call that modifies nothing", rigTx{fn: "deregister_validator"}, "", statusSucceeded},
		{"bond", rigTx{fn: "bond", args: binary.LittleEndian.AppendUint64(nil, 5000), mutable: refAt(f.coin, 1)}, "", statusSucceeded},
		{"failed call on a coin", rigTx{fn: "nothing", mutable: refAt(f.coin, 1)}, "execution_error", statusFailed},
		{"failed call on a coin and an object", rigTx{fn: "nothing", mutable: beside, objects: object}, "execution_error", statusFailed},
		{"failed creation beside an object", rigTx{fn: "nothing", reps: []uint16{0}, mutable: refAt(f.target, 1), objects: object},
			"execution_error", statusFailed},
		{"call on an object", rigTx{fn: "set_object", args: overwriteArgs(f.target), mutable: refAt(f.target, 1), objects: object},
			"", statusEntrusted},
		{"failed call on an object", rigTx{fn: "nothing", mutable: refAt(f.target, 1), objects: object}, "execution_error", statusEntrusted},
	}
}

// overwriteArgs encodes a set_object call on id.
func overwriteArgs(id Hash) []byte {
	return append(bytes.Clone(id[:]), borshBytes("after")...)
}

// statusName is the name an event publishes for a status, empty for none.
func statusName(status txStatus) string {
	if status == 0 {
		return ""
	}

	return status.String()
}

// TestStatusPerOutcome takes every way out of the commit path, on a holder and on a
// node without the bodies. The status stored must be the one of the way out, the
// event must publish it, and a second arrival must leave it alone.
func TestStatusPerOutcome(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	for _, tc := range append(append(f.forgottenCases(), f.refusedCases()...), f.executedCases()...) {
		t.Run(tc.name, func(t *testing.T) {
			for _, holds := range []bool{true, false} {
				rig := f.statusRig(t, holds)
				tc.tx.key = key
				if tc.tx.gasCoin == nil {
					tc.tx.gasCoin = f.gas[:]
				}
				atx := rig.sign(tc.tx)

				reason := tc.reason
				if tc.status == statusEntrusted && !holds {
					reason = "" // only a holder sees the pod fail
				}
				rig.requireOutcome(t, atx, reason, statusName(tc.status))
				rig.requireStatus(t, atx, tc.status)

				if tc.status != 0 {
					rig.requireOutcome(t, atx, "duplicate", "")
					rig.requireStatus(t, atx, tc.status)
				}
			}
		})
	}
}

// requireOutcome commits a transaction and checks what its event publishes.
func (r *commitRig) requireOutcome(t *testing.T, atx []byte, reason, status string) {
	t.Helper()

	buf := captureEvents(t)
	r.commitAt(1, atx)

	records := eventsNamed(t, buf, events.EvTxCommitted)
	if len(records) != 1 {
		t.Fatalf("want one verdict, got %v", records)
	}
	if got := records[0]; got["reason"] != reason || got["status"] != status {
		t.Fatalf("want reason %q and status %q, got %v", reason, status, got)
	}
}

// requireStatus checks that the node remembers the transaction alone with the given
// status, or remembers nothing when it is zero.
func (r *commitRig) requireStatus(t *testing.T, atx []byte, want txStatus) {
	t.Helper()

	records := r.family(t, committedTxPrefix)
	if want == 0 {
		if len(records) != 0 {
			t.Fatalf("a transaction that leaves nothing is remembered: %x", records)
		}
		return
	}

	tx := types.GetRootAsAttestedTransaction(atx, 0).Transaction(nil)
	key := string(committedTxKey(tx.ValidUntil(), Hash(tx.HashBytes())))
	if len(records) != 1 || records[key] != string([]byte{byte(want)}) {
		t.Fatalf("want the transaction remembered as %s, got %x", want, records)
	}
}

// family copies the entries the node stores under one prefix.
func (r *commitRig) family(t *testing.T, prefix []byte) map[string]string {
	t.Helper()

	entries := make(map[string]string)
	for key, value := range r.stored(t) {
		if bytes.HasPrefix([]byte(key), prefix) {
			entries[key] = value
		}
	}

	return entries
}

// TestStatusOfNoTransaction commits a wrapper that holds no transaction: there is
// nothing to remember, and nothing to tell.
func TestStatusOfNoTransaction(t *testing.T) {
	rig := newCommitRig(t, true)
	rig.fund(Hash{0xF2}, Hash{0x01}, 1)
	buf := captureEvents(t)

	builder := flatbuffers.NewBuilder(64)
	types.AttestedTransactionStart(builder)
	builder.Finish(types.AttestedTransactionEnd(builder))
	rig.commitAt(1, builder.FinishedBytes())

	if records := eventsNamed(t, buf, events.EvTxCommitted); len(records) != 0 {
		t.Errorf("a verdict was published: %v", records)
	}
	rig.requireStatus(t, nil, 0)
}

// TestHolderAndStrangerWriteOneStatus commits calls that only holders run, one that
// succeeds and one that fails, on a node that holds the object and on one that does
// not. A holder that wrote the result it saw would leave another state than the rest
// of the network.
func TestHolderAndStrangerWriteOneStatus(t *testing.T) {
	key, owner := newAccount(t)
	f := newAttachedFixture(owner)

	for _, fn := range []string{"set_object", "nothing"} {
		t.Run(fn, func(t *testing.T) {
			spec := rigTx{key: key, fn: fn, args: overwriteArgs(f.target), gasCoin: f.gas[:],
				mutable: append(refAt(f.target, 1), refAt(f.other, 1)...), objects: [][]byte{f.body, f.otherBody}}

			holder, stranger := f.rig(t, true), f.rig(t, false)
			atx := holder.sign(spec)

			if verdict := holder.commit(t, atx); verdict.Success != (fn == "set_object") {
				t.Fatalf("the holder did not run the call: %+v", verdict)
			}
			if verdict := stranger.commit(t, atx); !verdict.Success {
				t.Fatalf("a node that holds nothing ran the call: %+v", verdict)
			}

			holder.requireStatus(t, atx, statusEntrusted)
			stranger.requireStatus(t, atx, statusEntrusted)
		})
	}
}

// TestStatusOutlivesItsLastEpoch commits a transaction in the last round of its last
// epoch. Its status must stay for the whole next epoch, or no signed state would ever
// hold it, and go after that. A replay is refused all along.
func TestStatusOutlivesItsLastEpoch(t *testing.T) {
	const boundary = lifetimeEpochLength
	rig, creation := newLifetimeRig(t)

	farthest := Hash{0xFA}
	rig.dag.tracker.markCommitted(math.MaxUint64, farthest)

	last := creation(genesis.Terms{ValidUntil: 0})
	rig.requireCommits(t, boundary, last)

	rig.crossBoundary(boundary)
	if !rig.dag.tracker.wasCommitted(math.MaxUint64, farthest) {
		t.Fatal("the end of the first epoch forgot the last one there is")
	}

	tx := types.GetRootAsAttestedTransaction(last, 0).Transaction(nil)
	key := string(committedTxKey(0, Hash(tx.HashBytes())))
	for _, round := range []uint64{boundary + 1, 2 * boundary} {
		rig.requireNoTrace(t, round, last, FailExpired)
		if got := rig.family(t, committedTxPrefix)[key]; got != string([]byte{byte(statusSucceeded)}) {
			t.Fatalf("round %d: the status reads %x", round, got)
		}
	}

	rig.crossBoundary(2 * boundary)
	if _, kept := rig.family(t, committedTxPrefix)[key]; kept {
		t.Fatal("the status is still there an epoch after the last one")
	}
	rig.requireNoTrace(t, 2*boundary+1, last, FailExpired)
}
