package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"sync"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/storage"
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

	t.Fatalf("bootstrap node did not commit past round %d within the deadline (cursor=%d)",
		start+minRounds, dag.LastCommittedRound())
}

// TestBuildValidatorSetRestoresLiveSetOnRestart is co-factor (a) of the bootstrap
// restart bug at the init seam. A bootstrap node seeds genesis, the founder bonds extra
// self-stake above its genesis figure, a second validator joins the live set, and the
// node commits a round — persisting that live set with the commit cursor. On restart,
// buildValidatorSet over the same data directory must rebuild the full live set: the
// founder with its bonded (not genesis) self-stake and the second validator with its
// own stake and reward coin. Before the fix the restart started from the bare local
// identity, collapsing total_bonded to the founder's genesis self-stake.
func TestBuildValidatorSetRestoresLiveSetOnRestart(t *testing.T) {
	dir := t.TempDir()
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// Session 1: seed genesis, diverge the founder's live stake, add a second validator,
	// and commit so the live set is persisted through the normal path.
	n1, db1 := bootstrapTestNode(t, dir, privKey)
	n1.seedGenesisState()

	owner := deriveOwner(privKey)
	is := genesis.BuildInitialState(n1.genesisConfig(), owner)
	founder := consensus.Hash(is.Pubkey)

	const founderBond = uint64(7_000)
	wantFounderStake := is.SelfStake + founderBond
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

	// Session 2: fresh buildValidatorSet over the same data directory.
	db2, err := storage.New(dir)
	if err != nil {
		t.Fatalf("reopen storage: %v", err)
	}
	defer db2.Close()

	n2 := &Node{cfg: &Config{Bootstrap: true, PrivateKey: privKey}, storage: db2}
	vs := n2.buildValidatorSet()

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
		n.cfg.Bootstrap, n.cfg.MinValidators, n.cfg.EpochLength = true, 1, epochLength
		if err := n.initConsensus(); err != nil {
			t.Fatalf("initConsensus: %v", err)
		}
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

	open := func() (*Node, func()) {
		n, free := newFetchTestNodeAt(t, dir, key)
		n.cfg.Bootstrap, n.cfg.MinValidators, n.cfg.EpochLength = true, 1, 2

		return n, free
	}

	n, free := open()
	if err := n.initConsensus(); err != nil {
		t.Fatalf("initConsensus: %v", err)
	}
	waitForCommit(t, n.dag, 0, n.cfg.EpochLength+1)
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

	restarted, free := open()
	defer free()
	err = restarted.initConsensus()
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
