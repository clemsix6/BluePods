package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	nodesync "BluePods/internal/sync"
)

// waitForCommit blocks until the DAG advances its commit cursor at least minRound
// rounds past start, or fails after the deadline. A committed round is what writes the
// live validator set to storage, so the test waits for one after its mutations.
func waitForCommit(t *testing.T, dag *consensus.DAG, start uint64, minRounds uint64) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if dag.LastCommittedRound() >= start+minRounds {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}

	t.Fatalf("the node did not commit past round %d within the deadline (cursor=%d)",
		start+minRounds, dag.LastCommittedRound())
}

// TestRestartRestoresLiveSet restarts a founder that seeded genesis. It bonds extra
// self-stake above its genesis figure, a second validator joins the live set, and the
// node commits a round — persisting that live set with the commit cursor. A restart over
// the same data directory must rebuild the full live set: the founder with its bonded
// (not genesis) self-stake and the second validator with its own stake and reward coin.
// Starting from the founders would collapse total_bonded to their genesis self-stake.
func TestRestartRestoresLiveSet(t *testing.T) {
	dir := t.TempDir()
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Session 1: seed genesis, diverge the founder's live stake, add a second validator,
	// and commit so the live set is persisted through the normal path.
	n1, db1 := bootstrapTestNode(t, dir, privKey)

	owner := deriveOwner(privKey)
	founder := consensus.Hash(owner)

	const founderBond = uint64(7_000)
	wantFounderStake := n1.cfg.Network.Founders[0].Stake + founderBond
	n1.dag.ValidatorSet().SetSelfStake(founder, wantFounderStake)

	var other consensus.Hash
	other[0], other[31] = 0xAB, 0xCD
	var otherBLS [48]byte
	otherBLS[0] = 0x09
	otherCoin := consensus.Hash{0x77, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x42}
	const otherStake = uint64(55_000)
	n1.dag.ValidatorSet().AddWithStake(other, "10.0.0.9:9009", otherBLS, otherStake, 0, false)
	n1.dag.ValidatorSet().SetRewardCoin(other, otherCoin)

	start := n1.dag.LastCommittedRound()
	waitForCommit(t, n1.dag, start, 1)

	n1.dag.Close()
	if err := db1.Close(); err != nil {
		t.Fatalf("close first session storage: %v", err)
	}

	// Session 2: the node starts again over the same data directory.
	n2, free := newFetchTestNodeAt(t, dir, privKey)
	defer free()
	openConsensus(t, n2)
	defer n2.dag.Close()
	vs := n2.dag.ValidatorSet()

	if vs.Len() != 2 {
		t.Fatalf("restored %d validators, want 2 (validator-set membership lost on restart)", vs.Len())
	}

	fInfo := vs.Get(founder)
	if fInfo == nil {
		t.Fatal("founder absent from validator set after restart")
	}
	if fInfo.SelfStake != wantFounderStake {
		t.Errorf("founder self-stake after restart = %d, want %d (bond discarded / collapsed to genesis)",
			fInfo.SelfStake, wantFounderStake)
	}

	oInfo := vs.Get(other)
	if oInfo == nil {
		t.Fatal("second validator absent from validator set after restart")
	}
	if oInfo.SelfStake != otherStake {
		t.Errorf("second validator self-stake after restart = %d, want %d", oInfo.SelfStake, otherStake)
	}
	if oInfo.RewardCoin != otherCoin {
		t.Errorf("second validator reward coin after restart = %x, want %x", oInfo.RewardCoin[:4], otherCoin[:4])
	}
}

// TestHoldersSurviveARestart registers a validator in the middle of an epoch, then
// restarts the node. Until the next boundary the validators holding each object
// stay the ones frozen for the epoch, as on the nodes that did not restart.
func TestHoldersSurviveARestart(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	const epochLength = 8

	open := func() (*Node, func()) {
		n, free := newFetchTestNodeAt(t, dir, key)
		n.cfg.Network.EpochLength = epochLength
		openConsensus(t, n)
		stop := sync.OnceFunc(func() {
			n.dag.Close()
			free()
		})
		t.Cleanup(stop)

		return n, stop
	}

	n, stop := open()
	waitForCommit(t, n.dag, 0, epochLength+1)
	epoch := n.dag.Epoch()
	n.dag.ValidatorSet().AddWithStake(consensus.Hash{0xAB}, "10.0.0.9:9009", [48]byte{9}, 55_000, 0, false)
	waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 1)
	requireSoleHolder(t, n, "before the restart")
	stop()

	restarted, _ := open()
	requireSoleHolder(t, restarted, "after the restart")
	if n := restarted.dag.ValidatorSet().Len(); n != 2 || restarted.dag.Epoch() != epoch {
		t.Fatalf("restarted with %d validators in epoch %d, want 2 in epoch %d: the test proves nothing", n, restarted.dag.Epoch(), epoch)
	}
}

// TestRestart_StopsOnAnUnreadableCommittee cuts the committee a node froze for its epoch,
// then restarts it: it must refuse to start, and say what is wrong, rather than run the
// epoch with the holders it could still read.
func TestRestart_StopsOnAnUnreadableCommittee(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	n, free := newFetchTestNodeAt(t, dir, key)
	openConsensus(t, n)
	n.dag.Close()

	holders := []byte("m:epochHolders")
	frozen, err := n.storage.Get(holders)
	if err != nil || len(frozen) == 0 {
		t.Fatalf("setup: no committee on disk: %v", err)
	}
	if err := n.storage.Set(holders, frozen[:len(frozen)-1]); err != nil {
		t.Fatal(err)
	}
	free()

	restarted, free := newFetchTestNodeAt(t, dir, key)
	defer free()
	err = restarted.resumeConsensus()
	defer restarted.dag.Close()
	if err == nil || !strings.Contains(err.Error(), "frozen committee is truncated") {
		t.Fatalf("restart over a committee cut short: error %v", err)
	}
}

// requireSoleHolder checks that the node holds every object that has one holder.
func requireSoleHolder(t *testing.T, n *Node, when string) {
	t.Helper()

	const objects = 32
	held := 0
	for i := range objects {
		if n.isHolder([32]byte{byte(i)}, 1) {
			held++
		}
	}
	if held != objects {
		t.Errorf("%s, the node holds %d objects out of %d while its epoch has no other holder", when, held, objects)
	}
}

// openLoneFounder starts a network of one over a data directory, with the real system
// pod. stop closes the node and frees the directory, for a test that restarts it.
func openLoneFounder(t *testing.T, dir string, key ed25519.PrivateKey) (n *Node, stop func()) {
	t.Helper()

	return openFounder(t, dir, key, loneNetwork(t, key))
}

// openFounder is openLoneFounder on a network of the test's choice.
func openFounder(t *testing.T, dir string, key ed25519.PrivateKey, file *genesis.Network) (n *Node, stop func()) {
	t.Helper()

	wasm, err := os.ReadFile(systemPodPath)
	if err != nil {
		t.Skip("instrumented pod.wasm not found, run: cd pods/pod-system && make release")
	}
	pool := podvm.New()

	n, free := newFetchTestNodeAt(t, dir, key)
	n.cfg.Network = file
	n.state = state.New(n.storage, pool)
	if n.systemPod, err = pool.Load(wasm, nil); err != nil {
		t.Fatalf("load system pod: %v", err)
	}
	openConsensus(t, n)

	stop = sync.OnceFunc(func() {
		n.dag.Close()
		free()
		pool.Close()
	})
	t.Cleanup(stop)

	return n, stop
}

// buildUnbondTx builds the withdrawal of a founder's stake into its starting coin, which
// also pays for it.
func buildUnbondTx(key ed25519.PrivateKey, pod, coin consensus.Hash, version, amount uint64) []byte {
	const maxGas = 1000
	pub := key.Public().(ed25519.PublicKey)
	args := binary.LittleEndian.AppendUint64(nil, amount)
	refs := []genesis.ObjectRefData{{ID: coin, Version: version}}

	hash := blake3.Sum256(genesis.BuildUnsignedTxBytesWithRefs(pub, pod, "unbond", args, nil, maxGas, coin[:], refs, nil))
	b := flatbuffers.NewBuilder(512)
	b.Finish(genesis.BuildTxTableWithRefs(b, pub, pod, "unbond", args, nil, maxGas, coin[:], hash, ed25519.Sign(key, hash[:]), refs, nil))

	return genesis.WrapInATX(b.FinishedBytes())
}

// TestWithdrawnStakeStaysWithdrawn has a founder withdraw its whole stake, then restarts
// it several times. A stake of zero is not a fresh chain: given back, it would be a
// supply nobody minted, since the coin it went to keeps it as well.
func TestWithdrawnStakeStaysWithdrawn(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	founder := deriveOwner(key)
	coin := genesis.GenesisCoinID(founder)
	rewards := genesis.GenesisCoinID(ownerOf(key))

	n, stop := openLoneFounder(t, dir, key)
	stake := n.cfg.Network.Founders[0].Stake
	started := n.dag.ValidatorSet().Get(founder)
	if started.SelfStake != stake || started.RewardCoin != rewards {
		t.Fatalf("a network of one starts with founder %+v, want stake %d and its owner's coin", started, stake)
	}
	if got, want := requireSupplyIdentity(t, n, stake), stake+loneFounderCoin; got != want {
		t.Fatalf("a network of one starts with supply %d, want %d", got, want)
	}
	n.dag.SubmitTx(buildUnbondTx(key, n.systemPod, coin, 0, stake))
	for deadline := time.Now().Add(10 * time.Second); n.dag.ValidatorSet().Get(founder).SelfStake != 0; {
		if time.Now().After(deadline) {
			t.Fatal("the withdrawal was not applied")
		}
		time.Sleep(20 * time.Millisecond)
	}
	supply := requireSupplyIdentity(t, n, 0)

	for restart := 1; restart <= 3; restart++ {
		waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 1) // the restart reads what this session wrote
		stop()
		n, stop = openLoneFounder(t, dir, key)

		if got := n.dag.ValidatorSet().Get(founder); got == nil || got.SelfStake != 0 || got.RewardCoin != rewards {
			t.Errorf("restart %d: founder is %+v, want no stake and its reward coin", restart, got)
		}
		if got := requireSupplyIdentity(t, n, 0); got != supply {
			t.Fatalf("restart %d: supply %d, want %d", restart, got, supply)
		}
	}
}

// TestDepartedFounderStaysOut has a founder leave the network at an epoch boundary, then
// restarts it several times over its own state. The file still names it, with a stake:
// read as a source of members again, it would bring back a validator the others removed,
// and a stake whose coins it already got back.
func TestDepartedFounderStaysOut(t *testing.T) {
	dir := t.TempDir()
	staying, leaving := testNodeKey(t), testNodeKey(t)
	left := consensus.Hash(deriveOwner(leaving))

	// The one that stays outweighs the other enough to decide rounds without it.
	const stake = 1000 * genesis.MinValidatorStake
	file := fileNetwork(t, genesis.Network{Founders: []genesis.Founder{
		founderEntry(t, staying, stake), founderEntry(t, leaving, genesis.MinValidatorStake),
	}})
	file.EpochLength = 8

	n, stop := openFounder(t, dir, staying, file)
	if !n.dag.ValidatorSet().Contains(left) {
		t.Fatal("fixture: the founder that leaves was never there")
	}
	n.dag.SubmitTx(genesis.WrapInATX(genesis.BuildDeregisterValidatorRawTx(leaving, n.systemPod, genesis.NewTerms(0))))
	for deadline := time.Now().Add(20 * time.Second); n.dag.ValidatorSet().Contains(left); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the founder was not removed")
		}
	}
	waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 1) // the restart reads what this session wrote
	supply := requireSupplyIdentity(t, n, stake)
	stop()

	for restart := 1; restart <= 2; restart++ {
		n, stop = openFounder(t, dir, leaving, file)
		round := n.dag.Round()
		time.Sleep(1500 * time.Millisecond) // long enough for a validator to produce

		if n.dag.ValidatorSet().Contains(left) || n.dag.Round() != round {
			t.Errorf("restart %d: the founder is back in the live set, or produced from round %d to %d", restart, round, n.dag.Round())
		}
		if got := requireSupplyIdentity(t, n, stake); got != supply {
			t.Errorf("restart %d: supply %d, want %d", restart, got, supply)
		}
		stop()
	}
}

// requireSupplyIdentity checks the bonded total, and that the supply is exactly what the
// coins, stakes, deposits and undistributed fees add up to. It returns the supply.
func requireSupplyIdentity(t *testing.T, n *Node, bonded uint64) uint64 {
	t.Helper()

	fp := nodesync.ComputeFingerprint(n.dag, n.state)
	if fp.TotalBonded != bonded {
		t.Fatalf("bonded total %d, want %d", fp.TotalBonded, bonded)
	}
	if sum := fp.CoinsTotal + fp.TotalBonded + fp.Deposits + fp.FeesInFlight; sum != fp.TotalSupply {
		t.Fatalf("coins, stakes, deposits and fees add up to %d, supply is %d", sum, fp.TotalSupply)
	}

	return fp.TotalSupply
}
