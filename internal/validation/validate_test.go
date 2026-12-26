package validation

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

func TestValidateTx_Valid(t *testing.T) {
	txData := buildTestRawTx(t, nil)

	if err := ValidateTx(txData); err != nil {
		t.Fatalf("expected valid tx, got error: %v", err)
	}
}

func TestValidateTx_InvalidData(t *testing.T) {
	if err := ValidateTx([]byte("invalid")); err == nil {
		t.Fatal("expected error for malformed data")
	}
}

func TestValidateTx_EmptyData(t *testing.T) {
	if err := ValidateTx(nil); err == nil {
		t.Fatal("expected error for empty data")
	}
}

func TestValidateTx_WrongSignature(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.corruptSignature = true
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for corrupt signature")
	}
}

func TestValidateTx_TamperedHash(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.tamperedHash = true
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for tampered hash")
	}
}

// TestValidateTx_TermsAreSigned changes the last epoch, then the nonce, of a transaction
// someone signed. A nonce left out of the signature would let anyone turn one payment
// into as many as they like.
func TestValidateTx_TermsAreSigned(t *testing.T) {
	const until, nonce = 0xC7C7C7C7C7C7C7C7, 0xD8D8D8D8D8D8D8D8

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	signed := genesis.BuildDeregisterValidatorRawTx(key, [32]byte{0xAB}, genesis.Terms{ValidUntil: until, Nonce: nonce})
	if err := ValidateTx(signed); err != nil {
		t.Fatalf("the transaction its sender signed is refused: %v", err)
	}

	for name, value := range map[string]uint64{"last epoch": until, "nonce": nonce} {
		field := binary.LittleEndian.AppendUint64(nil, value)
		if count := bytes.Count(signed, field); count != 1 {
			t.Fatalf("the %s appears %d times in the transaction, want 1", name, count)
		}

		if err := ValidateTx(bytes.Replace(signed, field, []byte("changed!"), 1)); err == nil {
			t.Errorf("a transaction with another %s was accepted", name)
		}
	}
}

func TestValidateTx_MissingSender(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.senderSize = 0
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for missing sender")
	}
}

func TestValidateTx_ShortSignature(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.signatureSize = 32
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for short signature")
	}
}

func TestValidateTx_MissingPod(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.podSize = 0
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for missing pod")
	}
}

func TestValidateTx_EmptyFunctionName(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.functionName = ""
		o.emptyFuncName = true
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for empty function name")
	}
}

func TestValidateTx_BadRefIDSize_Read(t *testing.T) {
	txData := buildTxWithBadRefID(t, false)

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for bad ref ID size in read_refs")
	}
}

func TestValidateTx_BadRefIDSize_Mutable(t *testing.T) {
	txData := buildTxWithBadRefID(t, true)

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for bad ref ID size in mutable_refs")
	}
}

func TestValidateTx_TooManyObjectRefs(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.mutableRefs = makeUniqueRefs(41)
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for too many object refs")
	}
}

func TestValidateTx_DuplicateInMutableObjects(t *testing.T) {
	ref := makeUniqueRefs(1)
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.mutableRefs = append(ref, ref...)
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for duplicate mutable refs")
	}
}

func TestValidateTx_SameObjectInReadAndMutable(t *testing.T) {
	ref := makeUniqueRefs(1)
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.mutableRefs = ref
		o.readRefs = ref
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for same object in read and mutable")
	}
}

func TestValidateTx_ValidWithObjects(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.mutableRefs = makeUniqueRefsFrom(3, 1)
		o.readRefs = makeUniqueRefsFrom(2, 100)
	})

	if err := ValidateTx(txData); err != nil {
		t.Fatalf("expected valid tx, got error: %v", err)
	}
}

// TestValidateTx_WithOperations confirms a genuine declared-ops transaction —
// the shape pkg/client's Wallet.Transfer/TransferObject/buildSignedOpsTx
// build: zero pod, empty function name, one or more operations, applied at
// commit without pod execution — passes ingress validation. This used to be
// rejected outright by validateFieldSizes's unconditional non-empty function
// name check; it also doubles as coverage that rebuildUnsignedTx includes the
// operations field, since a mismatch there would fail the hash check below.
func TestValidateTx_WithOperations(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var zeroPod, gasCoin, newParent [32]byte
	gasCoin[0] = 0x22
	newParent[0] = 0x33

	ops := []genesis.DeclaredOp{{
		Kind:       0,
		ObjectID:   bytes.Repeat([]byte{0xA1}, 32),
		TargetKind: 0,
		Target:     newParent[:],
	}}

	unsignedBytes := genesis.BuildUnsignedTxBytesSponsored(
		pub, zeroPod, "", nil, nil, 1000, gasCoin[:], nil, nil, genesis.Terms{}, nil, ops,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableSponsored(
		builder, pub, zeroPod, "", nil, nil, 1000, gasCoin[:], hash, sig, nil, nil, genesis.Terms{}, nil, nil, ops,
	)
	builder.Finish(txOffset)

	if err := ValidateTx(builder.FinishedBytes()); err != nil {
		t.Fatalf("declared-ops transaction rejected at ingress: %v", err)
	}
}

// TestValidateTx_OpsWithFunctionNameRejected confirms a transaction carrying
// both a pod call (non-empty function name) and declared operations is
// rejected at ingress. This mirrors internal/consensus/ops.go's
// commitDeclaredOps, which already treats this mix as a guaranteed failure
// (ops and a pod call are mutually exclusive) — rejecting it here is cheaper
// than letting it pay a fee only to fail deterministically at commit.
func TestValidateTx_OpsWithFunctionNameRejected(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var pod, newParent [32]byte
	pod[0] = 0x11
	newParent[0] = 0x33

	ops := []genesis.DeclaredOp{{
		Kind:       0,
		ObjectID:   bytes.Repeat([]byte{0xA1}, 32),
		TargetKind: 0,
		Target:     newParent[:],
	}}

	unsignedBytes := genesis.BuildUnsignedTxBytesSponsored(
		pub, pod, "noop", nil, nil, 1000, nil, nil, nil, genesis.Terms{}, nil, ops,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableSponsored(
		builder, pub, pod, "noop", nil, nil, 1000, nil, hash, sig, nil, nil, genesis.Terms{}, nil, nil, ops,
	)
	builder.Finish(txOffset)

	if err := ValidateTx(builder.FinishedBytes()); err == nil {
		t.Fatal("expected error for transaction carrying both function name and operations")
	}
}

// TestValidateTx_OpsWithNonZeroPodRejected confirms a transaction carrying
// declared operations and a non-zero pod ID (but an empty function name) is
// also rejected at ingress. internal/consensus/ops.go's txHasPodCall treats a
// non-zero pod as a pod call even without a function name, so this mirrors
// that predicate exactly rather than checking the function name alone.
func TestValidateTx_OpsWithNonZeroPodRejected(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var pod, newParent [32]byte
	pod[0] = 0x11
	newParent[0] = 0x33

	ops := []genesis.DeclaredOp{{
		Kind:       0,
		ObjectID:   bytes.Repeat([]byte{0xA1}, 32),
		TargetKind: 0,
		Target:     newParent[:],
	}}

	unsignedBytes := genesis.BuildUnsignedTxBytesSponsored(
		pub, pod, "", nil, nil, 1000, nil, nil, nil, genesis.Terms{}, nil, ops,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableSponsored(
		builder, pub, pod, "", nil, nil, 1000, nil, hash, sig, nil, nil, genesis.Terms{}, nil, nil, ops,
	)
	builder.Finish(txOffset)

	if err := ValidateTx(builder.FinishedBytes()); err == nil {
		t.Fatal("expected error for transaction carrying both a non-zero pod and operations")
	}
}

// TestValidateTx_OpsWithReplicationEntriesRejected confirms a transaction
// carrying declared operations and created_objects_replication entries is
// rejected at ingress. Only a pod-creating transaction has objects to
// replicate: a declared-operation transaction creates none, so every entry it
// declares prices a storage deposit that the commit path debits from the gas
// coin, locks on no object, and never pools — coin supply leaving accounted
// state. The exclusivity is the same rule that forbids operations alongside a
// pod call, extended to the field that prices creation.
func TestValidateTx_OpsWithReplicationEntriesRejected(t *testing.T) {
	txData := buildShapeTx(t, "", []genesis.DeclaredOp{shapeTestOp()}, []uint16{0})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for transaction carrying both operations and replication entries")
	}
}

// TestValidateShape_BindsBeyondThisIngress exercises the gate directly, as the
// commit path runs it: internal/consensus re-checks these exact rules on every
// transaction a vertex carries, because a rule enforced only where a polite
// client enters binds nobody else — a byzantine producer includes what it
// likes, and a forged submission arrives wrapped in an ATX. The negative case
// is the one that must never be swept up with them: a pod call IS the
// transaction that creates the objects its replication entries describe.
func TestValidateShape_BindsBeyondThisIngress(t *testing.T) {
	op := shapeTestOp()

	cases := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{"ops_with_a_pod_call", buildShapeTx(t, "run", []genesis.DeclaredOp{op}, nil), true},
		{"ops_with_replication_entries", buildShapeTx(t, "", []genesis.DeclaredOp{op}, []uint16{0}), true},
		{"ops_past_the_bound", buildOpsTxWithNOperations(t, maxObjectRefs+1), true},
		{"ops_at_the_bound", buildOpsTxWithNOperations(t, maxObjectRefs), false},
		{"pod_call_with_replication_entries", buildShapeTx(t, "create", nil, []uint16{0, 0}), false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateShape(types.GetRootAsTransaction(tc.data, 0))

			if tc.wantErr && err == nil {
				t.Fatal("the shape must be rejected")
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("the shape must be accepted, got: %v", err)
			}
		})
	}
}

// shapeTestOp returns a well-formed reparent operation, the filler a shape test
// uses when what it exercises is the presence of operations, not their content.
func shapeTestOp() genesis.DeclaredOp {
	var newParent [32]byte
	newParent[0] = 0x33

	return genesis.DeclaredOp{
		Kind:       0,
		ObjectID:   bytes.Repeat([]byte{0xA1}, 32),
		TargetKind: 0,
		Target:     newParent[:],
	}
}

// buildShapeTx builds a signed transaction combining the three fields the shape
// gate reads: the function name, the declared operations, and the
// created_objects_replication entries.
func buildShapeTx(t *testing.T, funcName string, ops []genesis.DeclaredOp, reps []uint16) []byte {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var zeroPod [32]byte

	unsignedBytes := genesis.BuildUnsignedTxBytesSponsored(
		pub, zeroPod, funcName, nil, reps, 1000, nil, nil, nil, genesis.Terms{}, nil, ops,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableSponsored(
		builder, pub, zeroPod, funcName, nil, reps, 1000, nil, hash, sig, nil, nil, genesis.Terms{}, nil, nil, ops,
	)
	builder.Finish(txOffset)

	return builder.FinishedBytes()
}

// TestValidateTx_TooManyOperations confirms the declared-operation list is
// bounded by the same cap as the reference list: each operation rewrites SMT
// leaves on every node, so an unbounded list lets one transaction impose work
// far past the reference-capped baseline the fee schedule is calibrated
// against. A list at the cap is accepted; one operation past it is rejected.
func TestValidateTx_TooManyOperations(t *testing.T) {
	// Expressed against the reference cap on purpose: the rule is that the two
	// bounds are the same number, so a change to one that leaves the other
	// behind fails here.
	if err := ValidateTx(buildOpsTxWithNOperations(t, maxObjectRefs)); err != nil {
		t.Fatalf("a list at the cap must be accepted, got error: %v", err)
	}

	if err := ValidateTx(buildOpsTxWithNOperations(t, maxObjectRefs+1)); err == nil {
		t.Fatal("expected error for a declared-operation list past the cap")
	}
}

func TestValidateTx_MaxObjectRefs(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.mutableRefs = makeUniqueRefsFrom(8, 1)
		o.readRefs = makeUniqueRefsFrom(32, 100)
	})

	if err := ValidateTx(txData); err != nil {
		t.Fatalf("expected valid tx for exactly 40 refs, got error: %v", err)
	}
}

func TestValidateTx_SignedByDifferentKey(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.wrongSender = true
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for wrong sender pubkey")
	}
}

func TestValidateTx_GasCoinInvalidSize(t *testing.T) {
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.gasCoin = make([]byte, 16)
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for invalid gas_coin size")
	}
}

func TestValidateTx_DuplicateReadRefs(t *testing.T) {
	refs := makeUniqueRefs(1)
	txData := buildTestRawTx(t, func(o *txOptions) {
		o.readRefs = append(refs, refs[0])
	})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for duplicate read refs")
	}
}

func TestValidateTx_DomainRefNoID(t *testing.T) {
	txData := buildTxWithDomainRefs(t, []string{"example.pod"}, nil)

	if err := ValidateTx(txData); err != nil {
		t.Fatalf("expected valid tx for domain-only ref, got error: %v", err)
	}
}

func TestValidateTx_DuplicateDomainRef(t *testing.T) {
	txData := buildTxWithDomainRefs(t, []string{"dup.pod", "dup.pod"}, nil)

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for duplicate domain ref")
	}
}

func TestValidateTx_DuplicateDomainAcrossReadAndMutable(t *testing.T) {
	txData := buildTxWithDomainRefs(t, []string{"shared.pod"}, []string{"shared.pod"})

	if err := ValidateTx(txData); err == nil {
		t.Fatal("expected error for duplicate domain across read and mutable")
	}
}

func TestValidateTx_UniqueDomainRefs(t *testing.T) {
	txData := buildTxWithDomainRefs(t, []string{"alpha.pod", "beta.pod"}, nil)

	if err := ValidateTx(txData); err != nil {
		t.Fatalf("expected valid tx for unique domain refs, got error: %v", err)
	}
}

// TestValidateShape_ReferenceNamesItsObjectOneWay writes an ID beside a domain name.
// The commit path reads the ID, so accepting both would let made-up names carry one
// object past the uniqueness rule. No ID may stand beside a name, whatever its size: the
// signed body leaves out the ones it cannot read, so a relay could add them.
func TestValidateShape_ReferenceNamesItsObjectOneWay(t *testing.T) {
	for name, id := range map[string][]byte{
		"an object": bytes.Repeat([]byte{0xA1}, 32),
		"zero":      make([]byte, 32),
		"short":     {0xA1},
	} {
		for _, mutable := range []bool{true, false} {
			if err := ValidateShape(buildTxWithNamedRef(id, "example.pod", mutable)); err == nil {
				t.Errorf("%s, mutable=%v: an ID beside a domain name is accepted", name, mutable)
			}
		}
	}

	if err := ValidateShape(buildTxWithNamedRef(nil, "example.pod", true)); err != nil {
		t.Errorf("a reference by name alone is refused: %v", err)
	}
}

// TestValidateWrapper_BoundedByReferences checks that a wrapper carries at most one
// copy and one proof per reference, on either side of the bound.
func TestValidateWrapper_BoundedByReferences(t *testing.T) {
	for _, tc := range []struct {
		refs, objects, proofs int  // refs, objects and proofs count what the wrapper carries
		valid                 bool // valid is the verdict expected
	}{
		{0, 0, 0, true},
		{2, 0, 0, true},
		{2, 2, 2, true},
		{2, 3, 2, false},
		{2, 2, 3, false},
		{0, 0, 1, false},
	} {
		if err := ValidateWrapper(buildWrapper(tc.refs, tc.objects, tc.proofs)); (err == nil) != tc.valid {
			t.Errorf("%d references, %d copies, %d proofs: got %v, want valid=%v", tc.refs, tc.objects, tc.proofs, err, tc.valid)
		}
	}
}

// --- Test helpers ---

// buildTxWithNamedRef builds a transaction holding one reference with both fields
// written as given, which the ordinary builder would tidy up.
func buildTxWithNamedRef(id []byte, domain string, mutable bool) *types.Transaction {
	builder := flatbuffers.NewBuilder(256)
	idVec, name := builder.CreateByteVector(id), builder.CreateString(domain)

	types.ObjectRefStart(builder)
	types.ObjectRefAddId(builder, idVec)
	types.ObjectRefAddDomain(builder, name)
	ref := types.ObjectRefEnd(builder)

	types.TransactionStartMutableRefsVector(builder, 1)
	builder.PrependUOffsetT(ref)
	refs := builder.EndVector(1)

	types.TransactionStart(builder)
	if mutable {
		types.TransactionAddMutableRefs(builder, refs)
	} else {
		types.TransactionAddReadRefs(builder, refs)
	}
	builder.Finish(types.TransactionEnd(builder))

	return types.GetRootAsTransaction(builder.FinishedBytes(), 0)
}

// buildWrapper builds a wrapper with the given number of references, half of them
// read-only, copies and proofs. Only the counts matter, so the entries are empty.
func buildWrapper(refs, objects, proofs int) *types.AttestedTransaction {
	builder := flatbuffers.NewBuilder(256)

	empty := func(count int) flatbuffers.UOffsetT {
		entries := make([]flatbuffers.UOffsetT, count)
		for i := range entries {
			builder.StartObject(0)
			entries[i] = builder.EndObject()
		}
		return builder.CreateVectorOfTables(entries)
	}

	mutable, read, copies, quorums := empty(refs-refs/2), empty(refs/2), empty(objects), empty(proofs)

	types.TransactionStart(builder)
	types.TransactionAddMutableRefs(builder, mutable)
	types.TransactionAddReadRefs(builder, read)
	tx := types.TransactionEnd(builder)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, tx)
	types.AttestedTransactionAddObjects(builder, copies)
	types.AttestedTransactionAddProofs(builder, quorums)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return types.GetRootAsAttestedTransaction(builder.FinishedBytes(), 0)
}

// txOptions controls how buildTestRawTx constructs the transaction.
type txOptions struct {
	senderSize       int                     // override sender byte size (default 32)
	signatureSize    int                     // override signature byte size (default 64)
	podSize          int                     // override pod byte size (default 32)
	functionName     string                  // override function name (default "test")
	emptyFuncName    bool                    // force empty function name
	mutableRefs      []genesis.ObjectRefData // override mutable object refs
	readRefs         []genesis.ObjectRefData // override read object refs
	gasCoin          []byte                  // optional gas_coin bytes (nil = absent)
	corruptSignature bool                    // flip a bit in the signature
	tamperedHash     bool                    // use a wrong hash
	wrongSender      bool                    // sign with one key, put different sender
}

// buildTestRawTx creates a properly signed raw Transaction.
// The optional modifier function can alter the txOptions before building.
func buildTestRawTx(t *testing.T, modify func(*txOptions)) []byte {
	t.Helper()

	opts := &txOptions{
		senderSize:    32,
		signatureSize: 64,
		podSize:       32,
		functionName:  "test",
	}

	if modify != nil {
		modify(opts)
	}

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	sender := pub[:opts.senderSize]
	podBytes := make([]byte, opts.podSize)
	funcName := opts.functionName

	if opts.emptyFuncName {
		funcName = ""
	}

	unsignedBytes := buildUnsignedForTest(sender, podBytes, funcName, opts.mutableRefs, opts.readRefs, opts.gasCoin)
	hash := blake3.Sum256(unsignedBytes)

	if opts.tamperedHash {
		hash[0] ^= 0xFF
	}

	sig := ed25519.Sign(priv, hash[:])

	if opts.corruptSignature {
		sig[0] ^= 0xFF
	}

	if opts.wrongSender {
		otherPub, _, _ := ed25519.GenerateKey(rand.Reader)
		sender = otherPub[:opts.senderSize]
	}

	sigBytes := sig[:opts.signatureSize]

	return buildSignedForTest(sender, podBytes, funcName, hash, sigBytes, opts.mutableRefs, opts.readRefs, opts.gasCoin)
}

// buildUnsignedForTest creates unsigned Transaction bytes for hashing.
// Uses raw byte slices for sender/pod to allow testing with wrong sizes.
func buildUnsignedForTest(
	sender, pod []byte,
	funcName string,
	mutableRefs, readRefs []genesis.ObjectRefData,
	gasCoin []byte,
) []byte {
	builder := flatbuffers.NewBuilder(512)

	argsVec := builder.CreateByteVector([]byte{})
	senderVec := builder.CreateByteVector(sender)
	podVec := builder.CreateByteVector(pod)
	funcNameOff := builder.CreateString(funcName)

	var gasCoinVec flatbuffers.UOffsetT
	if len(gasCoin) > 0 {
		gasCoinVec = builder.CreateByteVector(gasCoin)
	}

	mutRefsVec := buildTestRefVector(builder, mutableRefs, true)
	readRefsVec := buildTestRefVector(builder, readRefs, false)

	types.TransactionStart(builder)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddArgs(builder, argsVec)

	if gasCoinVec != 0 {
		types.TransactionAddGasCoin(builder, gasCoinVec)
	}

	if mutRefsVec != 0 {
		types.TransactionAddMutableRefs(builder, mutRefsVec)
	}

	if readRefsVec != 0 {
		types.TransactionAddReadRefs(builder, readRefsVec)
	}

	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return builder.FinishedBytes()
}

// buildSignedForTest creates the final signed Transaction FlatBuffer.
func buildSignedForTest(
	sender, pod []byte,
	funcName string,
	hash [32]byte,
	sig []byte,
	mutableRefs, readRefs []genesis.ObjectRefData,
	gasCoin []byte,
) []byte {
	builder := flatbuffers.NewBuilder(1024)

	hashVec := builder.CreateByteVector(hash[:])
	sigVec := builder.CreateByteVector(sig)
	argsVec := builder.CreateByteVector([]byte{})
	senderVec := builder.CreateByteVector(sender)
	podVec := builder.CreateByteVector(pod)
	funcNameOff := builder.CreateString(funcName)

	var gasCoinVec flatbuffers.UOffsetT
	if len(gasCoin) > 0 {
		gasCoinVec = builder.CreateByteVector(gasCoin)
	}

	mutRefsVec := buildTestRefVector(builder, mutableRefs, true)
	readRefsVec := buildTestRefVector(builder, readRefs, false)

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddSignature(builder, sigVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddArgs(builder, argsVec)

	if gasCoinVec != 0 {
		types.TransactionAddGasCoin(builder, gasCoinVec)
	}

	if mutRefsVec != 0 {
		types.TransactionAddMutableRefs(builder, mutRefsVec)
	}

	if readRefsVec != 0 {
		types.TransactionAddReadRefs(builder, readRefsVec)
	}

	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return builder.FinishedBytes()
}

// buildTestRefVector builds an ObjectRef vector from ObjectRefData slices for tests.
func buildTestRefVector(builder *flatbuffers.Builder, refs []genesis.ObjectRefData, mutable bool) flatbuffers.UOffsetT {
	if len(refs) == 0 {
		return 0
	}

	offsets := make([]flatbuffers.UOffsetT, len(refs))

	for i, ref := range refs {
		idVec := builder.CreateByteVector(ref.ID[:])

		types.ObjectRefStart(builder)
		types.ObjectRefAddId(builder, idVec)
		types.ObjectRefAddVersion(builder, ref.Version)
		offsets[i] = types.ObjectRefEnd(builder)
	}

	if mutable {
		types.TransactionStartMutableRefsVector(builder, len(offsets))
	} else {
		types.TransactionStartReadRefsVector(builder, len(offsets))
	}

	for i := len(offsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(offsets[i])
	}

	return builder.EndVector(len(offsets))
}

// buildTxWithBadRefID creates a Transaction with an ObjectRef containing a 16-byte ID.
// If mutable is true, the bad ref is in mutable_refs; otherwise in read_refs.
func buildTxWithBadRefID(t *testing.T, mutable bool) []byte {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var pod [32]byte
	builder := flatbuffers.NewBuilder(1024)

	unsignedBytes := genesis.BuildUnsignedTxBytesWithRefs(
		pub, pod, "test", []byte{}, nil, 0, nil, nil, nil,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	hashVec := builder.CreateByteVector(hash[:])
	sigVec := builder.CreateByteVector(sig)
	argsVec := builder.CreateByteVector([]byte{})
	senderVec := builder.CreateByteVector(pub)
	podVec := builder.CreateByteVector(pod[:])
	funcNameOff := builder.CreateString("test")

	// Build a bad ObjectRef with 16-byte ID (should be 32)
	badID := builder.CreateByteVector(make([]byte, 16))
	types.ObjectRefStart(builder)
	types.ObjectRefAddId(builder, badID)
	types.ObjectRefAddVersion(builder, 1)
	badRefOff := types.ObjectRefEnd(builder)

	var mutRefsVec, readRefsVec flatbuffers.UOffsetT

	if mutable {
		types.TransactionStartMutableRefsVector(builder, 1)
		builder.PrependUOffsetT(badRefOff)
		mutRefsVec = builder.EndVector(1)
	} else {
		types.TransactionStartReadRefsVector(builder, 1)
		builder.PrependUOffsetT(badRefOff)
		readRefsVec = builder.EndVector(1)
	}

	types.TransactionStart(builder)
	types.TransactionAddHash(builder, hashVec)
	types.TransactionAddSender(builder, senderVec)
	types.TransactionAddSignature(builder, sigVec)
	types.TransactionAddPod(builder, podVec)
	types.TransactionAddFunctionName(builder, funcNameOff)
	types.TransactionAddArgs(builder, argsVec)

	if mutable {
		types.TransactionAddMutableRefs(builder, mutRefsVec)
	} else {
		types.TransactionAddReadRefs(builder, readRefsVec)
	}

	txOff := types.TransactionEnd(builder)
	builder.Finish(txOff)

	return builder.FinishedBytes()
}

// buildTxWithDomainRefs creates a signed Transaction with domain-based ObjectRefs.
func buildTxWithDomainRefs(t *testing.T, mutableDomains, readDomains []string) []byte {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var pod [32]byte

	var mutableRefs, readRefs []genesis.ObjectRefData
	for _, d := range mutableDomains {
		mutableRefs = append(mutableRefs, genesis.ObjectRefData{Domain: d})
	}
	for _, d := range readDomains {
		readRefs = append(readRefs, genesis.ObjectRefData{Domain: d})
	}

	unsignedBytes := genesis.BuildUnsignedTxBytesWithRefs(pub, pod, "test", nil, nil, 0, nil, mutableRefs, readRefs)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableWithRefs(builder, pub, pod, "test", nil, nil, 0, nil, hash, sig, mutableRefs, readRefs)
	builder.Finish(txOffset)

	return builder.FinishedBytes()
}

// buildOpsTxWithNOperations creates a signed declared-operations Transaction
// carrying n reparent operations, each on its own object.
func buildOpsTxWithNOperations(t *testing.T, n int) []byte {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	var zeroPod, newParent [32]byte
	newParent[0] = 0x33

	ops := make([]genesis.DeclaredOp, n)
	for i := range ops {
		objectID := make([]byte, 32)
		binary.LittleEndian.PutUint32(objectID, uint32(i+1))

		ops[i] = genesis.DeclaredOp{Kind: 0, ObjectID: objectID, TargetKind: 0, Target: newParent[:]}
	}

	unsignedBytes := genesis.BuildUnsignedTxBytesSponsored(
		pub, zeroPod, "", nil, nil, 1000, nil, nil, nil, genesis.Terms{}, nil, ops,
	)
	hash := blake3.Sum256(unsignedBytes)
	sig := ed25519.Sign(priv, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOffset := genesis.BuildTxTableSponsored(
		builder, pub, zeroPod, "", nil, nil, 1000, nil, hash, sig, nil, nil, genesis.Terms{}, nil, nil, ops,
	)
	builder.Finish(txOffset)

	return builder.FinishedBytes()
}

// makeUniqueRefsFrom creates n unique ObjectRefData entries starting from a given seed.
func makeUniqueRefsFrom(n int, startSeed int) []genesis.ObjectRefData {
	refs := make([]genesis.ObjectRefData, n)

	for i := 0; i < n; i++ {
		binary.LittleEndian.PutUint32(refs[i].ID[:], uint32(startSeed+i))
		refs[i].Version = 1
	}

	return refs
}

// makeUniqueRefs creates n unique ObjectRefData entries starting from seed 1.
func makeUniqueRefs(n int) []genesis.ObjectRefData {
	return makeUniqueRefsFrom(n, 1)
}
