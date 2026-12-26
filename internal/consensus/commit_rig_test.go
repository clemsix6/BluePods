package consensus

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"os"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/attest"
	"BluePods/internal/genesis"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/types"
)

// systemPodPath locates the instrumented system pod from this package's directory.
const systemPodPath = "../../pods/pod-system/build/pod.wasm"

// commitRig is one node's commit path with nothing mocked behind it: the real
// state layer, the real system pod, real signatures and real fees. Two rigs fed
// the same transactions must end in the same committed state whatever objects
// each one holds.
type commitRig struct {
	dag *DAG         // dag is the commit path under test
	st  *state.State // st is the node's object store and executor
	pod Hash         // pod is the system pod's ID

	pooled uint64 // pooled is what committed transactions paid into the reward pool
}

// newCommitRig builds a node. holds decides which replicated objects it stores
// and executes; singletons are always held.
func newCommitRig(t *testing.T, holds bool) *commitRig {
	t.Helper()

	wasm, err := os.ReadFile(systemPodPath)
	if err != nil {
		t.Skip("instrumented pod.wasm not found, run: cd pods/pod-system && make release")
	}

	pool := podvm.New()
	t.Cleanup(func() { _ = pool.Close() })

	pod, err := pool.Load(wasm, nil)
	if err != nil {
		t.Fatalf("load system pod: %v", err)
	}

	db := newTestStorage(t)
	st := state.New(db, pool)
	st.SetSystemPod(pod)
	validators, vs := newTestValidatorSet(3)

	dag := New(db, vs, &mockBroadcaster{}, pod, 0, validators[0].privKey, st)
	t.Cleanup(dag.Close)

	isHolder := func(_ [32]byte, replication uint16) bool { return replication == 0 || holds }
	dag.SetIsHolder(isHolder)
	st.SetIsHolder(isHolder)
	st.SetOnObjectCreated(dag.TrackObject)
	st.SetOnContentChanged(dag.SetContentHash)
	st.SetParentValidator(func(kind byte, parent, sender [32]byte, _ *types.Transaction) bool {
		return dag.ControlsParent(kind, parent, sender)
	})
	dag.SetOnObjectDeleted(st.DeleteObject)
	dag.SetOnObjectReparented(st.ReparentObject)

	params := DefaultFeeParams()
	dag.SetFeeSystem(st, &params, func([32]byte, int) []Hash { return nil })
	dag.SetDomainStore(st)
	dag.SetATXProofVerifier(verifyRigProofs)
	st.SetStorageFees(params.StorageFee, params.IndexEntryFee, params.StorageRefundBPS, vs.Len())
	st.SetInstructionsPerGas(params.InstructionsPerGas)

	return &commitRig{dag: dag, st: st, pod: pod}
}

// fund gives owner a singleton coin, tracked at the version its body carries.
func (r *commitRig) fund(id, owner Hash, balance uint64) {
	r.st.AddCoins(balance)
	r.store(buildTestCoinObject(id, balance, owner, 0))
}

// store installs an object as its creation would have left it: the tracker and
// the stored body agree on its version.
func (r *commitRig) store(data []byte) {
	obj := types.GetRootAsObject(data, 0)

	r.st.SetObject(data)
	r.dag.TrackObject(Hash(obj.IdBytes()), obj.Version(), obj.Replication(), obj.Fees(), obj.ParentKind(), Hash(obj.OwnerBytes()), trackedContentHash(data))
}

// trackedContentHash returns the content hash the creation of a stored object leaves
// in its tracking entry: none for a singleton.
func trackedContentHash(data []byte) Hash {
	obj := types.GetRootAsObject(data, 0)
	if obj.Replication() == 0 {
		return Hash{}
	}

	return attest.ContentHash(obj.Kind(), obj.ContentBytes())
}

// commit runs one attested transaction through the commit path and returns its verdict.
// It holds the commit lock as the commit loop does, since the node's own loop is running.
func (r *commitRig) commit(t *testing.T, atx []byte) CommittedTx {
	t.Helper()

	verdict, ok := r.commitAt(1, atx)
	if !ok {
		t.Fatal("the transaction produced no verdict")
	}

	return verdict
}

// commitAt is commit at a given round. A transaction skipped as already processed
// produces no verdict.
func (r *commitRig) commitAt(round uint64, atx []byte) (CommittedTx, bool) {
	r.dag.commitMu.Lock()
	split := r.dag.executeTx(types.GetRootAsAttestedTransaction(atx, 0), round, Hash{}, nil, Hash{})
	r.dag.commitMu.Unlock()

	r.pooled += split.Epoch

	select {
	case verdict := <-r.dag.Committed():
		return verdict, true
	default:
		return CommittedTx{}, false
	}
}

// bodyVersion reads the version a client sees: the one in the stored object.
func (r *commitRig) bodyVersion(t *testing.T, id Hash) uint64 {
	t.Helper()

	data := r.st.GetObject(id)
	if data == nil {
		t.Fatalf("object %x is not stored", id[:4])
	}

	return types.GetRootAsObject(data, 0).Version()
}

// drain drops the verdicts nobody read, so the next commit reads its own.
func (r *commitRig) drain() {
	for {
		select {
		case <-r.dag.Committed():
		default:
			return
		}
	}
}

// rigTx describes a transaction to sign.
type rigTx struct {
	key     ed25519.PrivateKey      // key signs the transaction
	fn      string                  // fn is the pod function, empty for declared operations
	args    []byte                  // args are the Borsh-encoded arguments
	reps    []uint16                // reps are the created objects' replication factors
	maxGas  uint64                  // maxGas is the declared gas budget, zero for the client library's
	gasCoin []byte                  // gasCoin pays the fee, nil when absent
	mutable []genesis.ObjectRefData // mutable lists the mutable references
	relayed []genesis.ObjectRefData // relayed replaces mutable once the sender has signed, nil to send what was signed
	read    []genesis.ObjectRefData // read lists the read-only references
	deleted []byte                  // deleted is the declared deletion set
	ops     []genesis.DeclaredOp    // ops are the declared operations
	objects [][]byte                // objects are the attested copies carried beside the transaction
	terms   genesis.Terms           // terms are the last epoch and the nonce, zero for the genesis epoch
	proofs  []rigProof              // proofs accompany the copies, nil for the genuine proof of each one
}

// rigProof is a quorum proof: the object it claims to be for, and the body the
// holders really signed.
type rigProof struct {
	id     Hash   // id is the object the proof names
	signed []byte // signed is the stored body behind the signature
}

// genuineProofs returns what honest holders give for bodies they store.
func genuineProofs(bodies ...[]byte) []rigProof {
	proofs := make([]rigProof, len(bodies))
	for i, body := range bodies {
		proofs[i] = rigProof{id: Hash(types.GetRootAsObject(body, 0).IdBytes()), signed: body}
	}

	return proofs
}

// rigHolders is the one key that signs for every holder quorum on the bench. Who
// makes a quorum is the aggregation package's rule, tested there; what matters here
// is that a signature binds the whole body it was made over.
var rigHolders = func() *attest.BLSKeyPair {
	key, err := attest.GenerateBLSKeyFromSeed(make([]byte, 32))
	if err != nil {
		panic(err)
	}

	return key
}()

// verifyRigProofs checks each proof against the attached copy it names, as the
// node's verifier does.
func verifyRigProofs(atx *types.AttestedTransaction, _ uint64) error {
	var proof types.QuorumProof
	for i := 0; i < atx.ProofsLength(); i++ {
		atx.Proofs(&proof, i)

		obj := attachedObject(atx, proof.ObjectIdBytes())
		if obj == nil {
			return fmt.Errorf("proof %d names no attached object", i)
		}

		hash := attest.ComputeObjectHash(obj)
		if !attest.Verify(proof.BlsSignatureBytes(), hash[:], rigHolders.PublicKeyBytes()) {
			return fmt.Errorf("proof %d does not sign the attached copy", i)
		}
	}

	return nil
}

// attachedObject returns the first attached copy with the given ID, or nil.
func attachedObject(atx *types.AttestedTransaction, id []byte) *types.Object {
	for i := 0; i < atx.ObjectsLength(); i++ {
		obj := new(types.Object)
		if atx.Objects(obj, i) && bytes.Equal(obj.IdBytes(), id) {
			return obj
		}
	}

	return nil
}

// sign builds the attested transaction a node would receive for spec.
func (r *commitRig) sign(spec rigTx) []byte {
	sender := spec.key.Public().(ed25519.PublicKey)

	var pod [32]byte
	if spec.fn != "" {
		pod = r.pod
	}

	maxGas := spec.maxGas
	if maxGas == 0 {
		maxGas = 1000
	}

	body := genesis.BuildUnsignedTxBytesSponsored(sender, pod, spec.fn, spec.args, spec.reps, maxGas,
		spec.gasCoin, spec.mutable, spec.read, spec.terms, spec.deleted, spec.ops)
	hash := blake3.Sum256(body)

	mutable := spec.mutable
	if spec.relayed != nil {
		mutable = spec.relayed
	}

	builder := flatbuffers.NewBuilder(1024)
	txOff := genesis.BuildTxTableSponsored(builder, sender, pod, spec.fn, spec.args, spec.reps, maxGas,
		spec.gasCoin, hash, ed25519.Sign(spec.key, hash[:]), mutable, spec.read, spec.terms, nil, spec.deleted, spec.ops)

	proofs := spec.proofs
	if proofs == nil {
		proofs = genuineProofs(spec.objects...)
	}

	return finishRigATX(builder, txOff, spec.objects, proofs)
}

// finishRigATX wraps a built transaction, its attached copies and their proofs into an ATX.
func finishRigATX(builder *flatbuffers.Builder, txOff flatbuffers.UOffsetT, objects [][]byte, proofs []rigProof) []byte {
	offsets := make([]flatbuffers.UOffsetT, len(objects))
	for i, data := range objects {
		offsets[i] = rebuildObject(builder, types.GetRootAsObject(data, 0))
	}

	types.AttestedTransactionStartObjectsVector(builder, len(offsets))
	for i := len(offsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(offsets[i])
	}
	objVec := builder.EndVector(len(offsets))

	proofOffsets := make([]flatbuffers.UOffsetT, len(proofs))
	for i, proof := range proofs {
		hash := attest.ComputeObjectHash(types.GetRootAsObject(proof.signed, 0))
		proofOffsets[i] = buildProof(builder, proof.id, rigHolders.Sign(hash[:]))
	}

	types.AttestedTransactionStartProofsVector(builder, len(proofOffsets))
	for i := len(proofOffsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(proofOffsets[i])
	}
	proofVec := builder.EndVector(len(proofOffsets))

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, proofVec)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return builder.FinishedBytes()
}

// buildProof writes a quorum proof naming id. A test that wires no proof verifier
// passes a nil signature: the commit path still requires the proof to be there.
func buildProof(builder *flatbuffers.Builder, id Hash, signature []byte) flatbuffers.UOffsetT {
	idVec := builder.CreateByteVector(id[:])
	sigVec := builder.CreateByteVector(signature)
	bitmapVec := builder.CreateByteVector([]byte{1})

	types.QuorumProofStart(builder)
	types.QuorumProofAddObjectId(builder, idVec)
	types.QuorumProofAddBlsSignature(builder, sigVec)
	types.QuorumProofAddSignerBitmap(builder, bitmapVec)

	return types.QuorumProofEnd(builder)
}

// newAccount returns a signing key and its public key as a Hash.
func newAccount(t *testing.T) (ed25519.PrivateKey, Hash) {
	t.Helper()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return priv, Hash(pub)
}

// splitArgs encodes the system pod's split arguments.
func splitArgs(amount uint64, owner Hash) []byte {
	return append(binary.LittleEndian.AppendUint64(nil, amount), owner[:]...)
}

// refAt references an object at a version.
func refAt(id Hash, version uint64) []genesis.ObjectRefData {
	return []genesis.ObjectRefData{{ID: id, Version: version}}
}

// createArgs encodes the system pod's create_object arguments.
func createArgs(owner Hash, replication uint16, content string) []byte {
	return append(binary.LittleEndian.AppendUint16(bytes.Clone(owner[:]), replication), borshBytes(content)...)
}
