package consensus

import (
	"crypto/ed25519"
	"encoding/binary"
	"slices"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/genesis"
	"BluePods/internal/storage"
	"BluePods/internal/types"
	"BluePods/internal/validation"
	"BluePods/test/fuzzguard"
)

// fuzzRig is a node's consensus state with everything a hostile transaction can
// reach wired in: a funded gas coin, an owned object, fees, domains.
type fuzzRig struct {
	dag     *DAG           // dag is the system under test, its background loops stopped
	coins   *mockCoinStore // coins backs the gas coin and the owned object
	params  FeeParams      // params are the fee parameters the DAG reads
	known   testValidator  // known is a validator of the set, which a hostile producer may be
	sender  Hash           // sender signs the transactions and owns coin and object
	coin    Hash           // coin is the sender's funded gas coin
	object  Hash           // object is a singleton the sender owns
	counter uint64         // counter makes every transaction hash unique
}

// newFuzzRig builds the rig. The background loops are stopped so that a failure
// always belongs to the input under test.
func newFuzzRig(f *testing.F) *fuzzRig {
	f.Helper()

	db, err := storage.New(f.TempDir())
	if err != nil {
		f.Fatalf("storage: %v", err)
	}
	f.Cleanup(func() { db.Close() })

	validators, vs := newTestValidatorSet(4)
	r := &fuzzRig{
		coins: newMockCoinStore(), params: DefaultFeeParams(), known: validators[1],
		sender: Hash{0xA1}, coin: Hash{0xC0}, object: Hash{0x0B},
	}
	r.dag = New(db, vs, &mockBroadcaster{}, testSystemPod, 0, validators[0].privKey, nil,
		WithDomainStore(newMockDomainStore()))
	disableTxAuth(r.dag)
	r.dag.SetFeeSystem(r.coins, &r.params, nil)

	close(r.dag.stop)
	r.dag.wg.Wait()

	return r
}

// reset puts the coin and the object back, so no input starves the next one.
func (r *fuzzRig) reset() {
	r.coins.SetObject(buildTestCoinObject(r.coin, 1<<50, r.sender, 0))
	r.coins.SetObject(buildInvariantObject(r.object, r.sender, 0, []byte("content"), 10))
	r.dag.TrackObject(r.coin, 0, 0, 0, 0, r.sender)
	r.dag.TrackObject(r.object, 0, 0, 10, 0, r.sender)
}

// atx builds a valid attested transaction paying with the rig's coin.
func (r *fuzzRig) atx(pod Hash, function string, args, deleted []byte, replication []uint16, ops []genesis.DeclaredOp) []byte {
	refs := []genesis.ObjectRefData{{ID: r.object}}

	builder := flatbuffers.NewBuilder(1024)
	builder.Finish(genesis.BuildTxTableSponsored(builder, r.sender[:], pod, function, args, replication,
		1<<20, r.coin[:], Hash{}, make([]byte, ed25519.SignatureSize), refs, nil,
		genesis.Sponsorship{}, nil, deleted, ops))

	return genesis.WrapInATX(builder.FinishedBytes())
}

// seeds returns one attested transaction per protocol entry point, well formed and
// with arguments that lie about their own length.
func (r *fuzzRig) seeds() [][]byte {
	overflow := []byte{0xFC, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0}
	overflowKey := append(binary.LittleEndian.AppendUint32(nil, 0), 0xF8, 0xFF, 0xFF, 0xFF, 0, 0, 0, 0)
	register := genesis.EncodeRegisterValidatorArgs([]byte("127.0.0.1:1"), make([]byte, 48), make([]byte, 96), r.coin)
	stake := binary.LittleEndian.AppendUint64(nil, 1000)
	delegate := append(append([]byte{}, r.known.pubKey[:]...), stake...)

	var out [][]byte
	for _, function := range []string{registerValidatorFunc, deregisterValidatorFunc, bondFunc, unbondFunc, delegateFunc, undelegateFunc, "split"} {
		for _, args := range [][]byte{nil, overflow, overflowKey, register, stake, delegate} {
			out = append(out, r.atx(testSystemPod, function, args, nil, nil, nil))
		}
	}

	for kind := uint8(0); kind < 8; kind++ {
		for _, target := range [][]byte{nil, r.sender[:], {0x01}} {
			op := genesis.DeclaredOp{Kind: kind, ObjectID: r.object[:], Target: target, Name: "name", TermEpochs: 1}
			out = append(out, r.atx(Hash{}, "", nil, nil, nil, []genesis.DeclaredOp{op}))
		}
	}

	return append(out,
		r.atx(Hash{0x77}, "delete", nil, r.object[:], nil, nil),
		r.atx(Hash{0x77}, "delete", nil, []byte{0x01, 0x02}, nil, nil),
		r.atx(Hash{0x77}, "create", nil, nil, []uint16{0, 5, 65535}, nil),
	)
}

// commit runs one attested transaction through the commit path of a node, exactly
// when a vertex could have carried it there: ingress and gossip both verify the
// structure of what they let in, and nothing past them checks it again.
func (r *fuzzRig) commit(data []byte) {
	if validation.VerifyAttestedTx(data) != nil {
		return
	}

	atx := types.GetRootAsAttestedTransaction(data, 0)
	r.counter++
	binary.LittleEndian.PutUint64(padded(atx.Transaction(nil).HashBytes()), r.counter)
	if validation.VerifyAttestedTx(data) != nil {
		return
	}

	r.reset()
	r.dag.executeTx(atx, 1, r.known.pubKey, nil, Hash{0x01})
}

// padded returns b when it can hold a counter, or a scratch buffer.
func padded(b []byte) []byte {
	if len(b) < 8 {
		return make([]byte, 8)
	}

	return b
}

// FuzzCommitTransaction checks that no transaction a vertex can carry makes a node
// panic when it commits. Every node commits the same transactions, so one such
// transaction stops the whole network at once.
func FuzzCommitTransaction(f *testing.F) {
	r := newFuzzRig(f)
	for i, seed := range r.seeds() {
		if err := validation.VerifyAttestedTx(seed); err != nil {
			f.Fatalf("seed %d never reaches the commit path: %v", i, err)
		}
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { r.commit(append([]byte{}, data...)) })
	})
}

// vertex builds a round-zero vertex carrying the given transactions, with room for
// the hashes and the signature reseal fills in.
func (r *fuzzRig) vertex(producer Hash, atxs ...[]byte) []byte {
	b := flatbuffers.NewBuilder(1024)

	offsets := make([]flatbuffers.UOffsetT, 0, len(atxs))
	for _, atx := range atxs {
		off, _ := r.dag.tryRebuildAttestedTx(b, atx)
		offsets = append(offsets, off)
	}

	txs := endOffsetVector(b, offsets, types.VertexStartTransactionsVector)
	parents := endOffsetVector(b, nil, types.VertexStartParentsVector)
	fees := r.dag.buildFeeSummary(b, atxs)
	hash, body, root := b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, 32)), b.CreateByteVector(make([]byte, 32))
	signature, producerVec := b.CreateByteVector(make([]byte, ed25519.SignatureSize)), b.CreateByteVector(producer[:])

	types.VertexStart(b)
	types.VertexAddHash(b, hash)
	types.VertexAddProducer(b, producerVec)
	types.VertexAddSignature(b, signature)
	types.VertexAddParents(b, parents)
	types.VertexAddTransactions(b, txs)
	types.VertexAddFeeSummary(b, fees)
	types.VertexAddIndexRoot(b, root)
	types.VertexAddBodyHash(b, body)
	b.Finish(types.VertexEnd(b))

	return b.FinishedBytes()
}

// danglingParents points a vertex's parent list outside its own buffer, leaving
// every other field readable.
func danglingParents(data []byte) []byte {
	const parentsSlot = 12

	table := types.GetRootAsVertex(data, 0).Table()
	at := table.Pos + flatbuffers.UOffsetT(table.Offset(parentsSlot))
	binary.LittleEndian.PutUint32(data[at:], 1<<30)

	return data
}

// reseal gives a vertex the producer, hashes and signature that make its content
// authentic, as a hostile validator can for any content. It reports whether the
// result is still well formed: in a buffer whose fields share bytes, writing one of
// them can break another.
func (r *fuzzRig) reseal(data []byte) bool {
	if validation.VerifyVertex(data) != nil {
		return false
	}

	v := types.GetRootAsVertex(data, 0)
	bodyField, hashField, signature := v.BodyHashBytes(), v.HashBytes(), v.SignatureBytes()

	copy(v.ProducerBytes(), r.known.pubKey[:])
	if validation.VerifyVertex(data) != nil {
		return false
	}

	identity, body := vertexIdentity(v)
	copy(bodyField, body[:])
	copy(hashField, identity[:])
	copy(signature, ed25519.Sign(r.known.privKey, identity[:]))

	return validation.VerifyVertex(data) == nil
}

// receive feeds a vertex to the node and then does what the node's loops do with
// it later: read the pending buffer, and commit it once stored.
func (r *fuzzRig) receive(data []byte) {
	r.reset()
	r.dag.AddVertex(data)

	r.dag.pendingMissingParents()
	r.dag.highestPendingRound()
	r.dag.pendingParentSnapshot()
	r.dag.processPendingVertices()

	if validation.VerifyVertex(data) == nil {
		if hash, _, ok := VertexIdentity(data); ok && r.dag.store.has(hash) {
			r.dag.processTransactions(r.dag.store.get(hash), hash, 1, nil)
		}
	}

	r.dag.pendingMu.Lock()
	clear(r.dag.pendingVertices)
	r.dag.pendingMu.Unlock()
}

// FuzzReceiveVertex checks that no vertex makes a node panic, neither when it
// arrives nor when the node comes back to it. Each input is tried as it is, then
// signed by a validator of the set.
func FuzzReceiveVertex(f *testing.F) {
	r := newFuzzRig(f)
	stranger := newTestValidator()

	f.Add([]byte{})
	f.Add([]byte{0xFF, 0xFF, 0xFF, 0x7F, 0, 0, 0, 0})
	f.Add(danglingParents(r.vertex(stranger.pubKey)))
	f.Add(r.vertex(stranger.pubKey))
	for i, atx := range r.seeds() {
		seed := r.vertex(r.known.pubKey, atx)
		if !r.reseal(append([]byte{}, seed...)) {
			f.Fatalf("seed %d cannot be signed, so nothing past the structure check is exercised", i)
		}
		f.Add(seed)
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { r.receive(append([]byte{}, data...)) })

		sealed := append([]byte{}, data...)
		if r.reseal(sealed) {
			fuzzguard.Bounded(t, data, func() { r.receive(sealed) })
		}
	})
}

// FuzzSyncedRegimeState checks the epoch state a joining node takes from the
// snapshot of a peer it cannot trust yet.
func FuzzSyncedRegimeState(f *testing.F) {
	r := newFuzzRig(f)

	header := make([]byte, 17)
	emptyBlobs := make([]byte, 8*4)

	f.Add([]byte{})
	f.Add(append([]byte{}, header...))
	f.Add(r.dag.encodeRegimeState())
	// Every blob empty, then a million epochs announced and none carried.
	emptyFees := make([]byte, 4)
	counters := binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(nil, 4), 1<<20)
	f.Add(slices.Concat(header, emptyBlobs, emptyFees, counters))

	f.Fuzz(func(t *testing.T, data []byte) {
		fuzzguard.Bounded(t, data, func() { r.dag.applyRegimeState(data) })
	})
}
