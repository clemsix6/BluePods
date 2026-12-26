package consensus

import (
	"bytes"
	"crypto/ed25519"
	"encoding/binary"
	"maps"
	"math"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// lifetimeEpochLength is the epoch length of the tests below.
const lifetimeEpochLength = 10

// newLifetimeRig builds a node with short epochs and one funded coin, and returns the
// transaction every test commits: a creation names no object version, so only its
// terms and the memory of having processed it can stop it.
func newLifetimeRig(t *testing.T) (*commitRig, func(terms genesis.Terms) []byte) {
	t.Helper()

	key, owner := newAccount(t)
	gas := Hash{0xF2}

	rig := newCommitRig(t, true)
	rig.dag.epochLength = lifetimeEpochLength
	rig.fund(gas, owner, 1_000_000)

	return rig, func(terms genesis.Terms) []byte {
		return rig.sign(rigTx{key: key, fn: "create_object", args: createArgs(owner, 0, "body"), reps: []uint16{0}, gasCoin: gas[:], terms: terms})
	}
}

// requireCommits fails unless the transaction executes.
func (r *commitRig) requireCommits(t *testing.T, round uint64, atx []byte) {
	t.Helper()

	before := r.stored(t)
	if verdict, _ := r.commitAt(round, atx); !verdict.Success {
		t.Fatalf("round %d: want a success, got %+v", round, verdict)
	}
	if maps.Equal(r.stored(t), before) {
		t.Fatalf("round %d: the transaction changed nothing", round)
	}
}

// requireNoTrace fails if the transaction changes anything the node stores, or gets
// another verdict than the expected one. No reason means skipped as already processed.
func (r *commitRig) requireNoTrace(t *testing.T, round uint64, atx []byte, want FailReason) {
	t.Helper()

	before, pooled := r.stored(t), r.pooled
	if verdict, ok := r.commitAt(round, atx); verdict.Success || verdict.Reason != want || ok != (want != FailNone) {
		t.Fatalf("round %d: want reason %q, got %+v", round, want, verdict)
	}
	if !maps.Equal(r.stored(t), before) || r.pooled != pooled {
		t.Fatalf("round %d: a transaction refused with reason %q left a trace", round, want)
	}
}

// remembered counts the transactions the node remembers having processed.
func (r *commitRig) remembered(t *testing.T) int {
	t.Helper()

	entries, err := CommittedTxs(r.dag.tracker.db)
	if err != nil {
		t.Fatalf("read the processed transactions: %v", err)
	}

	return len(entries) / committedTxSize
}

// crossBoundary runs the epoch transition the given round ends with.
func (r *commitRig) crossBoundary(round uint64) {
	r.dag.commitMu.Lock()
	defer r.dag.commitMu.Unlock()

	r.dag.transitionEpoch(round)
}

// TestLifetime_Window checks the accepted last epochs around a boundary, which
// belongs to the epoch it closes. Sponsored or not, the same window applies.
func TestLifetime_Window(t *testing.T) {
	validators, vs := newTestValidatorSet(1)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, validators[0].privKey, nil, WithEpochLength(lifetimeEpochLength))
	defer dag.Close()

	_, sender, _ := ed25519.GenerateKey(nil)
	_, sponsor, _ := ed25519.GenerateKey(nil)

	for round, epoch := range map[uint64]uint64{19: 1, 20: 1, 21: 2, 29: 2, 30: 2, 31: 3} {
		for validUntil, want := range map[uint64]FailReason{
			0:                                 FailExpired,
			epoch - 1:                         FailExpired,
			epoch:                             FailNone,
			epoch + genesis.MaxTxLifetime:     FailNone,
			epoch + genesis.MaxTxLifetime + 1: FailTooFar,
			math.MaxUint64:                    FailTooFar,
		} {
			sponsored := sponsoredTestTx(t, sender, sponsor, Hash{0x55}, validUntil)
			selfPaid := types.GetRootAsAttestedTransaction(genesis.WrapInATX(
				genesis.BuildDeregisterValidatorRawTx(sender, testSystemPod, genesis.Terms{ValidUntil: validUntil})), 0).Transaction(nil)

			for name, tx := range map[string]*types.Transaction{"sponsored": sponsored, "self-paid": selfPaid} {
				if got := dag.lifetimeRefusal(tx, round); got != want {
					t.Errorf("round %d, valid until epoch %d, %s: got %v, want %v", round, validUntil, name, got, want)
				}
			}
		}
	}
}

// TestLifetime_RefusalLeavesNoTrace commits a transaction before and after its
// window. It must cost nothing and stay unrecorded: a refusal that charged would let
// anyone who kept a copy charge its sender again and again.
func TestLifetime_RefusalLeavesNoTrace(t *testing.T) {
	const round, epoch = 25, 2
	rig, creation := newLifetimeRig(t)

	expired := creation(genesis.Terms{ValidUntil: epoch - 1})
	tooFar := creation(genesis.Terms{ValidUntil: epoch + 1 + genesis.MaxTxLifetime})

	for range 2 {
		rig.requireNoTrace(t, round, expired, FailExpired)
		rig.requireNoTrace(t, round, tooFar, FailTooFar)
	}

	// The refusal was not final: the same bytes stand once their window opens.
	rig.requireCommits(t, round+lifetimeEpochLength, tooFar)
}

// TestLifetime_BoundaryRound commits a transaction in the very round that ends its
// last epoch, then sends it again on both sides of the boundary: skipped until its
// last epoch is over, refused for its date afterwards, and never executed twice. Each
// is forgotten one epoch after its last one.
func TestLifetime_BoundaryRound(t *testing.T) {
	const boundary = lifetimeEpochLength
	rig, creation := newLifetimeRig(t)

	last, late := creation(genesis.Terms{ValidUntil: 0}), creation(genesis.Terms{ValidUntil: 0, Nonce: 1})
	longer := creation(genesis.Terms{ValidUntil: 1})

	rig.requireCommits(t, boundary, last)
	rig.requireCommits(t, boundary, longer)
	rig.requireNoTrace(t, boundary, last, FailNone)
	if got := rig.remembered(t); got != 2 {
		t.Fatalf("the node remembers %d transactions before the boundary, want 2", got)
	}

	rig.crossBoundary(boundary)
	if got := rig.remembered(t); got != 2 {
		t.Fatalf("the node remembers %d transactions after the boundary, want 2", got)
	}

	rig.requireNoTrace(t, boundary+1, last, FailExpired)
	rig.requireNoTrace(t, boundary+1, late, FailExpired)
	rig.requireNoTrace(t, boundary+1, longer, FailNone)
	rig.requireNoTrace(t, 2*boundary, longer, FailNone)

	rig.crossBoundary(2 * boundary)
	rig.requireNoTrace(t, 2*boundary+1, longer, FailExpired)
	if got := rig.remembered(t); got != 1 {
		t.Fatalf("the node remembers %d transactions an epoch later, want 1", got)
	}

	rig.crossBoundary(3 * boundary)
	if got := rig.remembered(t); got != 0 {
		t.Fatalf("the node still remembers %d transactions nobody can send again", got)
	}
}

// TestNonce_SameRequestTwice signs the same request twice. Each has its own nonce, so
// both must execute, while sending either one again changes nothing.
func TestNonce_SameRequestTwice(t *testing.T) {
	rig, creation := newLifetimeRig(t)
	first, second := creation(genesis.NewTerms(0)), creation(genesis.NewTerms(0))

	rig.requireCommits(t, 1, first)
	rig.requireCommits(t, 1, second)
	rig.requireNoTrace(t, 1, first, FailNone)
	rig.requireNoTrace(t, 1, second, FailNone)
}

// TestCommittedTxRecords_WholeOrNotAtAll checks a snapshot's list is read in the layout
// the commit path looks records up under, and refused whole for a cut entry or for a
// byte that is not a status.
func TestCommittedTxRecords_WholeOrNotAtAll(t *testing.T) {
	hash := Hash{0xAB}
	key := append(binary.BigEndian.AppendUint64(nil, 7), hash[:]...)
	entry := append(bytes.Clone(key), byte(statusFailed))

	records, err := CommittedTxRecords(entry)
	if err != nil || len(records) != 1 || string(records[0].Key) != string(committedTxKey(7, hash)) ||
		!bytes.Equal(records[0].Value, []byte{byte(statusFailed)}) {
		t.Fatalf("got %+v, %v", records, err)
	}

	for status := range 256 {
		valid := status >= int(statusRefused) && status <= int(statusEntrusted)
		if _, err := CommittedTxRecords(append(bytes.Clone(entry), append(bytes.Clone(key), byte(status))...)); (err == nil) != valid {
			t.Errorf("status %d: %v", status, err)
		}
	}

	if _, err := CommittedTxRecords(entry[:len(entry)-1]); err == nil {
		t.Error("a truncated entry was accepted")
	}
}

// TestLifetime_AForgedDateIsAForgery changes the last epoch of a transaction someone
// signed. Refusing it for its date would report the genuine one, which bears the same
// hash, as over for good.
func TestLifetime_AForgedDateIsAForgery(t *testing.T) {
	const mark = 0xC7C7C7C7C7C7C7C7
	rig, creation := newLifetimeRig(t)

	signed := creation(genesis.Terms{ValidUntil: mark})
	date := binary.LittleEndian.AppendUint64(nil, mark)
	if count := bytes.Count(signed, date); count != 1 {
		t.Fatalf("the last epoch appears %d times in the transaction, want 1", count)
	}

	rig.requireNoTrace(t, 25, bytes.Replace(signed, date, make([]byte, len(date)), 1), FailAuth)
}

// TestRefused_IsNotPlayedAgain sends again a transaction refused for want of funds, then
// one refused for a version that was not reached yet, once what stopped them is gone. The
// verdict was given and the fee taken: nobody may cash them a second time.
func TestRefused_IsNotPlayedAgain(t *testing.T) {
	key, owner := newAccount(t)
	gas, purse, coin := Hash{0xF2}, Hash{0xF3}, Hash{0xF4}

	rig := newCommitRig(t, true)
	rig.fund(gas, owner, 1_000_000)
	rig.fund(purse, owner, 10)
	rig.fund(coin, owner, 1_000_000)

	creation := rig.sign(rigTx{key: key, fn: "create_object", args: createArgs(owner, 0, "body"), reps: []uint16{0}, gasCoin: purse[:]})
	if verdict := rig.commit(t, creation); verdict.Reason != FailFee || rig.balance(purse) != 0 {
		t.Fatalf("want the purse emptied and the fee refused, got %+v with %d left", verdict, rig.balance(purse))
	}
	rig.fund(purse, owner, 1_000_000)
	rig.requireNoTrace(t, 1, creation, FailNone)

	split := func(version uint64) []byte {
		return rig.sign(rigTx{key: key, fn: "split", args: splitArgs(1000, owner), reps: []uint16{0}, gasCoin: gas[:], mutable: refAt(coin, version)})
	}
	early := split(2)
	if verdict := rig.commit(t, early); verdict.Reason != FailVersion {
		t.Fatalf("want a version conflict, got %+v", verdict)
	}
	rig.requireCommits(t, 1, split(1))
	if version := rig.bodyVersion(t, coin); version != 2 {
		t.Fatalf("the coin is at version %d, want the 2 the refused transaction names", version)
	}
	rig.requireNoTrace(t, 1, early, FailNone)
}
