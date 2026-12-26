package consensus

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"math/big"
	"slices"
	"sync/atomic"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/types"
)

// swollenCopies are the ways a relay can change a vertex's bytes without touching
// anything its identity or its signature covers.
var swollenCopies = []struct {
	name string                      // name says where the bytes went
	copy func(genuine []byte) []byte // copy returns the genuine vertex in another form
}{
	{"bytes appended", appendGap},
	{"bytes slipped inside", insertGap},
	{"fields in another order", func(genuine []byte) []byte {
		return rewriteVertex(genuine, types.GetRootAsVertex(genuine, 0).IndexRootBytes())
	}},
	{"oversized index root", func(genuine []byte) []byte {
		return rewriteVertex(genuine, make([]byte, 1<<16))
	}},
}

// appendGap returns the vertex followed by bytes nothing refers to.
func appendGap(genuine []byte) []byte {
	return append(append([]byte(nil), genuine...), make([]byte, 1<<20)...)
}

// insertGap returns the vertex with unused bytes between the root offset and the first
// table. Every other offset is relative, so only the root one has to move.
func insertGap(genuine []byte) []byte {
	const gap = 1 << 16

	out := binary.LittleEndian.AppendUint32(nil, binary.LittleEndian.Uint32(genuine)+gap)
	out = append(out, make([]byte, gap)...)

	return append(out, genuine[flatbuffers.SizeUOffsetT:]...)
}

// rewriteVertex returns the vertex rebuilt by the same library with its vectors written in
// another order and the given index root. A root of the wrong length reads as the zero one
// in the header, so the identity does not see it.
func rewriteVertex(genuine, indexRoot []byte) []byte {
	v := types.GetRootAsVertex(genuine, 0)
	builder := flatbuffers.NewBuilder(len(genuine))

	bodyHashVec := builder.CreateByteVector(v.BodyHashBytes())
	producerVec := builder.CreateByteVector(v.ProducerBytes())
	sigVec := builder.CreateByteVector(v.SignatureBytes())
	hashVec := builder.CreateByteVector(v.HashBytes())
	indexRootVec := builder.CreateByteVector(indexRoot)
	parentsVec := rebuildParentsVector(builder, v)
	txsVec := rebuildTxVector(builder, v)

	types.VertexStart(builder)
	types.VertexAddHash(builder, hashVec)
	types.VertexAddRound(builder, v.Round())
	types.VertexAddProducer(builder, producerVec)
	types.VertexAddSignature(builder, sigVec)
	types.VertexAddParents(builder, parentsVec)
	types.VertexAddTransactions(builder, txsVec)
	types.VertexAddEpoch(builder, v.Epoch())
	types.VertexAddTimestamp(builder, v.Timestamp())
	types.VertexAddFrontierRound(builder, v.FrontierRound())
	types.VertexAddIndexRoot(builder, indexRootVec)
	types.VertexAddBodyHash(builder, bodyHashVec)
	builder.Finish(types.VertexEnd(builder))

	return builder.FinishedBytes()
}

// TestVertexForm_SwollenCopyNeverReplacesTheVertex delivers a copy of a vertex in
// another form before the vertex itself, from a producer the node knows and from one it
// does not know yet. The copy is refused for good, and the genuine vertex still gets in
// with its own bytes.
func TestVertexForm_SwollenCopyNeverReplacesTheVertex(t *testing.T) {
	for _, tc := range swollenCopies {
		for _, known := range []bool{true, false} {
			name := tc.name + "/unknown producer"
			if known {
				name = tc.name + "/known producer"
			}

			t.Run(name, func(t *testing.T) {
				vals, vs := newTestValidatorSet(4)
				dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
				t.Cleanup(func() { dag.Close() })

				producer := vals[1]
				if !known {
					producer = newTestValidator()
				}

				genuine := buildTestVertex(t, producer, 0, nil, 0)
				hash := vertexHashOf(genuine)

				buf := captureEvents(t)
				swollen := tc.copy(genuine)
				if !bytes.Equal(canonicalVertex(types.GetRootAsVertex(swollen, 0)), genuine) {
					t.Fatal("the copy does not come back to the producer's bytes")
				}
				if dag.AddVertex(swollen) || dag.store.has(hash) {
					t.Fatalf("a copy of %d bytes of a vertex of %d was stored", len(swollen), len(genuine))
				}
				assertSingleVertexRejected(t, buf, hash, "not_canonical")

				dag.AddVertex(genuine)
				dag.validators.Add(producer.pubKey, "", [48]byte{})
				dag.processPendingVertices()

				if !bytes.Equal(dag.store.getRaw(hash), genuine) {
					t.Fatal("the genuine vertex is not stored with its own bytes")
				}
			})
		}
	}
}

// countBodyChecks returns the number of times the node has read a received body so far.
func countBodyChecks(dag *DAG) func() int {
	var checks atomic.Int64
	dag.onBodyCheck = func() { checks.Add(1) }

	return func() int { return int(checks.Load()) }
}

// TestVertexForm_ForgeryCostsNoBody sends vertices with a full body and a signature that
// does not hold. None may have its body read. A genuine vertex has it read once, even when
// it waits for its producer to register.
func TestVertexForm_ForgeryCostsNoBody(t *testing.T) {
	vals, vs := newTestValidatorSet(4)
	dag := New(newTestStorage(t), vs, nil, testSystemPod, 0, vals[0].privKey, nil, WithListenerMode())
	defer dag.Close()

	checks := countBodyChecks(dag)
	stranger := newTestValidator()
	genuine := buildFullBodyVertex(t, stranger)

	forgeries := map[string]func(v *types.Vertex) bool{
		"signature of nobody":        func(v *types.Vertex) bool { return v.MutateSignature(0, v.Signature(0)^1) },
		"another producer's name":    func(v *types.Vertex) bool { return copy(v.ProducerBytes(), vals[1].pubKey[:]) == 32 },
		"another body announced":     func(v *types.Vertex) bool { return v.MutateBodyHash(0, v.BodyHash(0)^1) },
		"identity of no such vertex": func(v *types.Vertex) bool { return v.MutateHash(0, v.Hash(0)^1) },
	}
	for name, forge := range forgeries {
		forged := append([]byte(nil), genuine...)
		if !forge(types.GetRootAsVertex(forged, 0)) {
			t.Fatalf("setup: %s changed nothing", name)
		}
		if dag.AddVertex(forged) || checks() != 0 {
			t.Fatalf("%s: the node read the body of a forgery", name)
		}
	}

	dag.AddVertex(genuine)
	dag.processPendingVertices()
	dag.validators.Add(stranger.pubKey, "", [48]byte{})
	dag.processPendingVertices()

	if !dag.store.has(vertexHashOf(genuine)) {
		t.Fatal("the genuine vertex is not stored")
	}
	if checks() != 1 {
		t.Fatalf("the body of the genuine vertex was read %d times, want 1", checks())
	}
}

// buildFullBodyVertex builds a round-zero vertex that carries transactions.
func buildFullBodyVertex(t *testing.T, v testValidator) []byte {
	t.Helper()

	producer := &DAG{store: newStore(newTestStorage(t)), privKey: v.privKey, pubKey: v.pubKey}
	txs := make([][]byte, 20)
	for i := range txs {
		txs[i] = buildTestATX(t, "form_fn", nil, nil, 0)
	}

	return producer.buildVertex(0, nil, txs)
}

// TestVertexForm_BothSignaturesOfOneVertexAreAccepted signs one vertex twice with
// different nonces. The signature is outside the identity, so both are the vertex: a node
// takes whichever comes first and stores one.
func TestVertexForm_BothSignaturesOfOneVertexAreAccepted(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	first := buildFullBodyVertex(t, vals[1])
	second := append([]byte(nil), first...)

	v := types.GetRootAsVertex(second, 0)
	copy(v.SignatureBytes(), signWithNonce(vals[1].privKey, v.HashBytes(), newTestValidator().privKey))
	if bytes.Equal(first, second) {
		t.Fatal("setup: the two signatures are the same")
	}

	for _, order := range [][2][]byte{{first, second}, {second, first}} {
		node := newIngressNode(t, vals)
		if !node.AddVertex(order[0]) {
			t.Fatal("a validly signed vertex is refused")
		}
		if node.AddVertex(order[1]) || node.store.countByRound(0) != 1 {
			t.Fatal("one vertex signed twice is stored twice")
		}
		if !bytes.Equal(node.store.getRaw(vertexHashOf(first)), order[0]) {
			t.Fatal("the second signature replaced the first")
		}
	}
}

// signWithNonce returns an Ed25519 signature (RFC 8032) whose nonce is the secret scalar
// of another key, which makes that key's public half the signature's first part.
func signWithNonce(key ed25519.PrivateKey, message []byte, nonce ed25519.PrivateKey) []byte {
	order, _ := new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)
	r := nonce.Public().(ed25519.PublicKey)
	pub := key.Public().(ed25519.PublicKey)
	digest := sha512.Sum512(slices.Concat(r, pub, message))

	s := new(big.Int).Mul(littleEndian(digest[:]), secretScalar(key))
	s.Add(s, secretScalar(nonce)).Mod(s, order)

	half := s.FillBytes(make([]byte, 32))
	slices.Reverse(half)

	return append(append([]byte(nil), r...), half...)
}

// secretScalar returns the clamped scalar an Ed25519 key signs with.
func secretScalar(key ed25519.PrivateKey) *big.Int {
	digest := sha512.Sum512(key.Seed())
	digest[0] &= 248
	digest[31] = digest[31]&127 | 64

	return littleEndian(digest[:32])
}

// littleEndian reads an integer written least significant byte first.
func littleEndian(b []byte) *big.Int {
	reversed := slices.Clone(b)
	slices.Reverse(reversed)

	return new(big.Int).SetBytes(reversed)
}

// TestVertexForm_UnreadableBodyIsRefusedNeverACrash cuts a vertex at each length, which
// leaves references past the end in every table, then checks the body as if the signature
// had held: a validator can sign the header of a body that cannot be read.
func TestVertexForm_UnreadableBodyIsRefusedNeverACrash(t *testing.T) {
	vals, _ := newTestValidatorSet(1)
	genuine := buildFullVertex(t, vals[0])
	dag := &DAG{}

	if err := checkBodyOf(dag, genuine); err != nil {
		t.Fatalf("setup: the whole vertex is refused: %v", err)
	}

	for i := range genuine {
		if err := checkBodyOf(dag, genuine[:i:i]); !errors.Is(err, errBadSignature) {
			t.Fatalf("the vertex cut at byte %d: got %v, want a refusal", i, err)
		}
	}
}

// checkBodyOf runs the body check over a buffer. The vertex is positioned by hand because
// finding the root of a broken buffer can panic before any check runs.
func checkBodyOf(dag *DAG, data []byte) error {
	v := &types.Vertex{}
	root := uint32(0)
	if len(data) >= flatbuffers.SizeUOffsetT {
		root = binary.LittleEndian.Uint32(data)
	}
	v.Init(data, flatbuffers.UOffsetT(root))

	return dag.validateBody(v, data)
}
