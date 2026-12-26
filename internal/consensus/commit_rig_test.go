package consensus

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"os"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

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
	st.SetParentValidator(func(kind byte, parent, sender [32]byte, _ *types.Transaction) bool {
		return dag.ControlsParent(kind, parent, sender)
	})
	dag.SetOnObjectDeleted(st.DeleteObject)
	dag.SetOnObjectReparented(st.ReparentObject)

	params := DefaultFeeParams()
	dag.SetFeeSystem(st, &params, func([32]byte, int) []Hash { return nil })
	dag.SetDomainStore(st)
	st.SetStorageFees(params.StorageFee, params.IndexEntryFee, params.StorageRefundBPS, vs.Len())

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
	r.dag.TrackObject(Hash(obj.IdBytes()), obj.Version(), obj.Replication(), obj.Fees(), obj.ParentKind(), Hash(obj.OwnerBytes()))
}

// commit runs one attested transaction through the commit path and returns its verdict.
func (r *commitRig) commit(t *testing.T, atx []byte) CommittedTx {
	t.Helper()

	split := r.dag.executeTx(types.GetRootAsAttestedTransaction(atx, 0), 1, Hash{}, nil, Hash{})
	r.pooled += split.Epoch

	select {
	case verdict := <-r.dag.Committed():
		return verdict
	default:
		t.Fatal("the transaction produced no verdict")
		return CommittedTx{}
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

// rigTx describes a transaction to sign.
type rigTx struct {
	key     ed25519.PrivateKey      // key signs the transaction
	fn      string                  // fn is the pod function, empty for declared operations
	args    []byte                  // args are the Borsh-encoded arguments
	reps    []uint16                // reps are the created objects' replication factors
	gasCoin []byte                  // gasCoin pays the fee, nil when absent
	mutable []genesis.ObjectRefData // mutable lists the mutable references
	deleted []byte                  // deleted is the declared deletion set
	ops     []genesis.DeclaredOp    // ops are the declared operations
	objects [][]byte                // objects are the attested copies carried beside the transaction
}

// sign builds the attested transaction a node would receive for spec.
func (r *commitRig) sign(spec rigTx) []byte {
	sender := spec.key.Public().(ed25519.PublicKey)

	var pod [32]byte
	if spec.fn != "" {
		pod = r.pod
	}

	const maxGas = 1000
	body := genesis.BuildUnsignedTxBytesSponsored(sender, pod, spec.fn, spec.args, spec.reps, maxGas,
		spec.gasCoin, spec.mutable, nil, genesis.Sponsorship{}, spec.deleted, spec.ops)
	hash := blake3.Sum256(body)

	builder := flatbuffers.NewBuilder(1024)
	txOff := genesis.BuildTxTableSponsored(builder, sender, pod, spec.fn, spec.args, spec.reps, maxGas,
		spec.gasCoin, hash, ed25519.Sign(spec.key, hash[:]), spec.mutable, nil, genesis.Sponsorship{}, nil, spec.deleted, spec.ops)

	return finishRigATX(builder, txOff, spec.objects)
}

// finishRigATX wraps a built transaction and its attested copies into an ATX without proofs.
func finishRigATX(builder *flatbuffers.Builder, txOff flatbuffers.UOffsetT, objects [][]byte) []byte {
	offsets := make([]flatbuffers.UOffsetT, len(objects))
	for i, data := range objects {
		offsets[i] = rebuildObject(builder, types.GetRootAsObject(data, 0))
	}

	types.AttestedTransactionStartObjectsVector(builder, len(offsets))
	for i := len(offsets) - 1; i >= 0; i-- {
		builder.PrependUOffsetT(offsets[i])
	}
	objVec := builder.EndVector(len(offsets))

	types.AttestedTransactionStartProofsVector(builder, 0)
	proofVec := builder.EndVector(0)

	types.AttestedTransactionStart(builder)
	types.AttestedTransactionAddTransaction(builder, txOff)
	types.AttestedTransactionAddObjects(builder, objVec)
	types.AttestedTransactionAddProofs(builder, proofVec)
	builder.Finish(types.AttestedTransactionEnd(builder))

	return builder.FinishedBytes()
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
