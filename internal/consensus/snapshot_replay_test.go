package consensus_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"os"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	nodesync "BluePods/internal/sync"
	"BluePods/internal/types"
)

// replayNode is a node's committed state, with the real state layer and system pod
// behind its commit path.
type replayNode struct {
	dag *consensus.DAG // dag is the commit path under test
	st  *state.State   // st is the node's object store and executor
	pod [32]byte       // pod is the system pod's ID
}

// newReplayNode builds a node on an empty data directory, or on the one a snapshot
// leaves behind when given one.
func newReplayNode(t *testing.T, snapshot []byte) *replayNode {
	t.Helper()

	wasm, err := os.ReadFile("../../pods/pod-system/build/pod.wasm")
	if err != nil {
		t.Skip("instrumented pod.wasm not found, run: cd pods/pod-system && make release")
	}

	pool := podvm.New()
	t.Cleanup(func() { _ = pool.Close() })

	pod, err := pool.Load(wasm, nil)
	requireNoErr(t, err)

	db, err := storage.New(t.TempDir())
	requireNoErr(t, err)
	t.Cleanup(func() { _ = db.Close() })

	st := state.New(db, pool)
	validators := consensus.NewValidatorSet(nil)

	var opts []consensus.Option
	if snapshot != nil {
		opts = applySnapshot(t, db, st, validators, snapshot)
	} else {
		validators.AddWithStake(consensus.Hash{0xFF}, "", [48]byte{}, 1, 0, false)
	}

	_, key, err := ed25519.GenerateKey(rand.Reader)
	requireNoErr(t, err)

	dag := consensus.New(db, validators, nil, pod, 0, key, st, opts...)
	t.Cleanup(dag.Close)

	params := consensus.DefaultFeeParams()
	dag.SetFeeSystem(st, &params, func([32]byte, int) []consensus.Hash { return nil })
	st.SetOnObjectCreated(dag.TrackObject)
	st.SetOnContentChanged(dag.SetContentHash)
	st.SetStorageFees(params.StorageFee, params.IndexEntryFee, params.StorageRefundBPS, 1)
	st.SetValidatorCount(validators.Len)
	st.SetInstructionsPerGas(params.InstructionsPerGas)

	return &replayNode{dag: dag, st: st, pod: pod}
}

// applySnapshot installs a snapshot the way a joining node does.
func applySnapshot(t *testing.T, db *storage.Storage, st *state.State, validators *consensus.ValidatorSet, data []byte) []consensus.Option {
	t.Helper()

	snapshot, err := nodesync.ApplySnapshot(db, data)
	requireNoErr(t, err)

	st.SetTotalSupply(snapshot.TotalSupply())
	st.SetCoinsTotal(snapshot.CoinsTotal())

	for _, v := range nodesync.ExtractValidators(snapshot) {
		validators.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
		validators.SetRewardCoin(v.Pubkey, v.RewardCoin)
	}

	entries, err := nodesync.ExtractTrackerEntries(snapshot)
	requireNoErr(t, err)

	return []consensus.Option{
		consensus.WithLastCommittedRound(snapshot.LastCommittedRound()),
		consensus.WithImportData(nodesync.ExtractVertices(snapshot), entries),
		consensus.WithIssuanceRate(snapshot.IssuanceRateMicro()),
		consensus.WithSyncedRegimeState(nodesync.ExtractRegimeState(snapshot)),
	}
}

// snapshot exports the node's state the way the snapshot manager does.
func (n *replayNode) snapshot(t *testing.T) []byte {
	t.Helper()

	cut := n.dag.ExportConsistentCut(100)
	defer cut.DBSnapshot.Close()

	data, err := nodesync.CreateSnapshot(cut.DBSnapshot, 0, cut.Validators, cut.Vertices, cut.TrackerEntries,
		n.st.ExportDomainsFrom(cut.DBSnapshot), cut.Supply, cut.CoinsTotal, cut.IssuanceRate, cut.Regime)
	requireNoErr(t, err)

	return data
}

// fund gives owner a coin to pay fees with.
func (n *replayNode) fund(id, owner [32]byte, balance uint64) {
	builder := flatbuffers.NewBuilder(256)
	idVec := builder.CreateByteVector(id[:])
	ownerVec := builder.CreateByteVector(owner[:])
	contentVec := builder.CreateByteVector(binary.LittleEndian.AppendUint64(nil, balance))

	types.ObjectStart(builder)
	types.ObjectAddId(builder, idVec)
	types.ObjectAddVersion(builder, 1)
	types.ObjectAddOwner(builder, ownerVec)
	types.ObjectAddContent(builder, contentVec)
	types.ObjectAddKind(builder, types.ObjectKindCoin)
	builder.Finish(types.ObjectEnd(builder))

	n.st.SetObject(builder.FinishedBytes())
	n.dag.TrackObject(id, 1, 0, 0, 0, owner, [32]byte{})
	n.st.SetTotalSupply(balance)
	n.st.AddCoins(balance)
}

// TestReplay_SameOnANodeBuiltFromASnapshot sends transactions again after a node
// joined from a snapshot taken once they had committed. None names an object
// version, so nothing but the memory of having processed them stops a replay: the
// joiner must have received it, or it would execute alone and fork.
func TestReplay_SameOnANodeBuiltFromASnapshot(t *testing.T) {
	pub, key, err := ed25519.GenerateKey(rand.Reader)
	requireNoErr(t, err)

	const budget = 1000
	owner, gas := [32]byte(pub), [32]byte{0xEE}

	creation := func(pod [32]byte) []byte {
		args := append(binary.LittleEndian.AppendUint16(owner[:], 0), 4, 0, 0, 0, 'd', 'a', 't', 'a')
		return genesis.BuildAttestedTx(key, pod, "create_object", args, []uint16{0}, budget, gas[:])
	}
	registration := func(pod [32]byte) []byte {
		args := genesis.EncodeRegisterValidatorArgs([]byte("127.0.0.1:9000"), nil, nil, [32]byte{})
		return genesis.BuildAttestedTx(key, pod, "register_validator", args, []uint16{0}, budget, nil)
	}
	departure := func(pod [32]byte) []byte {
		return genesis.BuildAttestedTx(key, pod, "deregister_validator", nil, nil, budget, nil)
	}

	full := newReplayNode(t, nil)
	full.fund(gas, owner, 1_000_000)

	history := [][]byte{creation(full.pod), registration(full.pod), departure(full.pod)}
	for _, atx := range history {
		full.dag.CommitATX(atx)
	}
	before := nodesync.ComputeFingerprint(full.dag, full.st)
	if before.CoinsTotal == 1_000_000 || before.Deposits == 0 {
		t.Fatalf("the creation did not commit: %+v", before)
	}

	joined := newReplayNode(t, full.snapshot(t))
	if got := nodesync.ComputeFingerprint(joined.dag, joined.st); got != before {
		t.Fatalf("the snapshot did not carry the whole state:\nsource %+v\njoined %+v", before, got)
	}

	for i, atx := range history {
		full.dag.CommitATX(atx)
		joined.dag.CommitATX(atx)

		if got := nodesync.ComputeFingerprint(full.dag, full.st); got != before {
			t.Fatalf("replay %d changed the node that had committed it:\nbefore %+v\nafter  %+v", i, before, got)
		}
		if got := nodesync.ComputeFingerprint(joined.dag, joined.st); got != before {
			t.Fatalf("replay %d executed on the joined node alone:\nbefore %+v\nafter  %+v", i, before, got)
		}
	}
}

// requireNoErr fails the test on an unexpected error.
func requireNoErr(t *testing.T, err error) {
	t.Helper()

	if err != nil {
		t.Fatal(err)
	}
}
