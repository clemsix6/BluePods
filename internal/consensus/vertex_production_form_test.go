package consensus

import (
	"bytes"
	"crypto/ed25519"
	"math/rand"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// newPricedNode builds a node over the committee with the fee system wired, so that it can
// put a transaction that names a gas coin in a vertex.
func newPricedNode(t *testing.T, committee []testValidator) *ingressNode {
	t.Helper()

	node := newIngressNode(t, committee)
	params := DefaultFeeParams()
	node.SetFeeSystem(newMockCoinStore(), &params, func(id [32]byte, replication int) []Hash {
		return attest.ComputeHolders(node.validators, id, replication)
	})

	return node
}

// requireAccepted produces a vertex with the transactions on one node, delivers it to
// another, and returns it as the second one stored it.
func requireAccepted(t *testing.T, producer, receiver *ingressNode, txs [][]byte) *types.Vertex {
	t.Helper()

	data := producer.buildVertex(0, nil, txs)
	if err := receiver.validateSignature(types.GetRootAsVertex(data, 0), data); err != nil {
		t.Fatalf("a peer refuses the vertex: %v", err)
	}
	if !receiver.AddVertex(data) {
		t.Fatal("a peer does not store the vertex")
	}

	hash := vertexHashOf(data)
	if !bytes.Equal(receiver.store.getRaw(hash), data) {
		t.Fatal("a peer stores other bytes than the ones produced")
	}

	return receiver.store.get(hash)
}

// clientTx is what a client chooses when it builds a transaction.
type clientTx struct {
	name       string                  // name says which kind of transaction it is
	function   string                  // function is the pod function called, empty for declared operations
	args       []byte                  // args are the serialized arguments
	created    []uint16                // created holds the replication of each created object
	maxGas     uint64                  // maxGas is the gas budget
	gasCoin    []byte                  // gasCoin is the coin that pays, absent for a registration
	mutable    []genesis.ObjectRefData // mutable are the references the transaction may change
	read       []genesis.ObjectRefData // read are the references it only reads
	sponsor    genesis.Sponsorship     // sponsor pays for the sender, when there is one
	sponsorSig []byte                  // sponsorSig is the sponsor's signature
	deleted    []byte                  // deleted are the declared deletions
	operations []genesis.DeclaredOp    // operations are the declared operations
}

// raw serializes the transaction the way every client does, signed by the sender.
func (c clientTx) raw(sender testValidator) []byte {
	pub := sender.pubKey[:]
	hash := blake3.Sum256(genesis.BuildUnsignedTxBytesSponsored(pub, testSystemPod, c.function, c.args, c.created,
		c.maxGas, c.gasCoin, c.mutable, c.read, c.sponsor, c.deleted, c.operations))

	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableSponsored(builder, pub, testSystemPod, c.function, c.args, c.created,
		c.maxGas, c.gasCoin, hash, ed25519.Sign(sender.privKey, hash[:]), c.mutable, c.read, c.sponsor,
		c.sponsorSig, c.deleted, c.operations))

	return builder.FinishedBytes()
}

// clientTxs returns one transaction of each kind a client can send.
func clientTxs() []clientTx {
	coin, id := fixtureBytes(0x0C, 32), fixtureBytes(0x0D, 32)
	ref := genesis.ObjectRefData{ID: Hash{0x0D}, Version: 3}
	fresh := genesis.ObjectRefData{ID: Hash{0x0E}}
	domain := genesis.ObjectRefData{Domain: "name.pod"}

	return []clientTx{
		{name: "registration, no gas coin", function: "register_validator", args: []byte("args"), created: []uint16{0}},
		{name: "deregistration, no argument", function: "deregister_validator"},
		{name: "empty argument vector", function: "noop", args: []byte{}, created: []uint16{}, gasCoin: []byte{}},
		{name: "split", function: "split", args: []byte("args"), created: []uint16{0}, maxGas: 9, gasCoin: coin, mutable: []genesis.ObjectRefData{ref}},
		{name: "object creation", function: "create_object", args: []byte("args"), created: []uint16{10, 0}, maxGas: 9, gasCoin: coin},
		{name: "version zero and domain references", function: "call", gasCoin: coin, mutable: []genesis.ObjectRefData{fresh, domain}, read: []genesis.ObjectRefData{domain, ref}},
		{name: "deletion", function: "delete_object", gasCoin: coin, mutable: []genesis.ObjectRefData{ref}, deleted: id},
		{name: "sponsored", function: "call", gasCoin: coin, sponsor: genesis.Sponsorship{FeePayer: fixtureBytes(0x0F, 32), ValidUntil: 4}, sponsorSig: fixtureBytes(0x10, 64)},
		{name: "every declared operation", gasCoin: coin, mutable: []genesis.ObjectRefData{ref}, operations: []genesis.DeclaredOp{
			{Kind: 0, ObjectID: id, TargetKind: 0, Target: id},
			{Kind: 0, ObjectID: id, TargetKind: 1, Target: id},
			{Kind: 1, ObjectID: id},
			{Kind: 2, ObjectID: id, Name: "name.pod", TermEpochs: 5},
			{Kind: 3, Name: "name.pod", TermEpochs: 5},
			{Kind: 4, ObjectID: id, Name: "name.pod"},
			{Kind: 5, Target: id, Name: "name.pod"},
			{Kind: 6, Name: "name.pod"},
		}},
	}
}

// TestProducedVertex_EveryClientTransactionIsAccepted puts each kind of transaction a
// client can send in a vertex, wrapped by the node or by the daemon with collected objects
// and proofs, and delivers the vertex to another node.
func TestProducedVertex_EveryClientTransactionIsAccepted(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	producer, receiver := newPricedNode(t, vals), newPricedNode(t, vals)

	requireAccepted(t, producer, receiver, nil)

	var all [][]byte
	for _, tx := range clientTxs() {
		raw := tx.raw(vals[2])
		wrapped, attested := genesis.WrapInATX(raw), attestedByDaemon(raw)
		all = append(all, wrapped, attested)

		t.Run(tx.name, func(t *testing.T) {
			for _, atx := range [][]byte{wrapped, attested} {
				stored := requireAccepted(t, producer, receiver, [][]byte{atx})
				requireCarries(t, stored, 0, raw)
			}
		})
	}

	if stored := requireAccepted(t, producer, receiver, all); stored.TransactionsLength() != len(all) {
		t.Fatalf("the vertex carries %d transactions of %d", stored.TransactionsLength(), len(all))
	}
}

// attestedByDaemon wraps a transaction as the daemon does, leaving out of the collected
// object the fields the daemon does not copy.
func attestedByDaemon(raw []byte) []byte {
	builder := flatbuffers.NewBuilder(1024)
	txOff := genesis.RebuildTxInBuilder(builder, types.GetRootAsTransaction(raw, 0))

	idVec := builder.CreateByteVector(fixtureBytes(0x31, 32))
	ownerVec := builder.CreateByteVector(fixtureBytes(0x41, 32))
	contentVec := builder.CreateByteVector(nil)
	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddReplication(builder, 10)
	types.ObjectAddContent(builder, contentVec)
	objects := []flatbuffers.UOffsetT{types.ObjectEnd(builder)}
	objectsVec := endOffsetVector(builder, objects, types.AttestedTransactionStartObjectsVector)
	proofs := []flatbuffers.UOffsetT{writeFixtureProof(builder, 0)}
	proofsVec := endOffsetVector(builder, proofs, types.AttestedTransactionStartProofsVector)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objectsVec)
	types.AttestedTransactionAddProofs(builder, proofsVec)
	types.AttestedTransactionAddAttestationEpoch(builder, 1)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return builder.FinishedBytes()
}

// requireCarries fails unless the vertex carries the raw transaction at the index with the
// content its sender signed.
func requireCarries(t *testing.T, v *types.Vertex, index int, raw []byte) {
	t.Helper()

	var atx types.AttestedTransaction
	if !v.Transactions(&atx, index) {
		t.Fatalf("the vertex carries no transaction %d", index)
	}

	got, want := atx.Transaction(nil), types.GetRootAsTransaction(raw, 0)
	if !bytes.Equal(rebuildUnsignedTxBody(got), rebuildUnsignedTxBody(want)) || !bytes.Equal(got.SignatureBytes(), want.SignatureBytes()) {
		t.Fatal("the transaction changed on its way into the vertex")
	}
}

// TestProducedVertex_AnyFieldLayoutIsAccepted writes transactions whose every field is, at
// random, absent, empty or set to its default, which no builder of this repository does but
// a client written elsewhere may. What production makes of them is accepted by a peer.
func TestProducedVertex_AnyFieldLayoutIsAccepted(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	producer, receiver := newPricedNode(t, vals), newPricedNode(t, vals)
	rng := rand.New(rand.NewSource(1))

	for range 500 {
		txs := make([][]byte, 1+rng.Intn(3))
		for i := range txs {
			txs[i] = looseWriter{flatbuffers.NewBuilder(1024), rng}.attestedTx()
		}

		if stored := requireAccepted(t, producer, receiver, txs); stored.TransactionsLength() != len(txs) {
			t.Fatalf("the vertex carries %d transactions of %d", stored.TransactionsLength(), len(txs))
		}
	}
}

// TestProducedVertex_SkippedTransactionLeavesNoTrace submits a transaction that turns out
// unreadable halfway through its rebuild, between two good ones. Whatever was written for
// it by then must not travel as unused bytes, or peers would refuse the vertex.
func TestProducedVertex_SkippedTransactionLeavesNoTrace(t *testing.T) {
	vals, _ := newTestValidatorSet(4)
	producer, receiver := newPricedNode(t, vals), newPricedNode(t, vals)
	raw := clientTxs()[0].raw(vals[2])

	broken := attestedByDaemon(raw)
	var proof types.QuorumProof
	if !types.GetRootAsAttestedTransaction(broken, 0).Proofs(&proof, 0) {
		t.Fatal("setup: no proof to break")
	}
	length := bytes.Index(broken, proof.BlsSignatureBytes()) - flatbuffers.SizeUOffsetT
	flatbuffers.WriteUOffsetT(broken[length:], flatbuffers.UOffsetT(len(broken)))

	good := genesis.WrapInATX(raw)
	stored := requireAccepted(t, producer, receiver, [][]byte{good, broken, good})
	if stored.TransactionsLength() != 2 {
		t.Fatalf("the vertex carries %d transactions, want the two good ones", stored.TransactionsLength())
	}
}
