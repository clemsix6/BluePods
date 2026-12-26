package main

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
)

// shortEpoch is how many rounds an epoch lasts in these tests. No file may set it that
// low, so it is written over the one that was read.
const shortEpoch = 8

// shortNetwork is the network of one founder, with epochs a test can wait for.
func shortNetwork(t *testing.T, n *Node) {
	t.Helper()

	n.cfg.Network = loneNetwork(t, n.cfg.PrivateKey)
	n.cfg.Network.EpochLength = shortEpoch
}

// runningFounder starts the engine of a lone founder with short epochs, and waits until
// it is in the given epoch.
func runningFounder(t *testing.T, epoch uint64) *Node {
	t.Helper()

	n := newFetchTestNode(t)
	shortNetwork(t, n)
	openConsensus(t, n)
	t.Cleanup(n.dag.Close)

	waitForCommit(t, n.dag, 0, 2)
	waitForEpoch(t, n, epoch)

	return n
}

// waitForEpoch waits until a node has entered the given epoch.
func waitForEpoch(t *testing.T, n *Node, epoch uint64) {
	t.Helper()

	for deadline := time.Now().Add(60 * time.Second); n.dag.Epoch() < epoch; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still in epoch %d, want %d", n.dag.Epoch(), epoch)
		}
	}
}

// joinerOf applies a snapshot of source, cut on the spot, to a node of the given
// network that has nothing. It returns the node, what it applied and the frontier the
// proof must reach.
func joinerOf(t *testing.T, source *Node, file *genesis.Network) (*Node, *snapshotResult, uint64) {
	t.Helper()

	cut := source.dag.ExportConsistentCut(100)
	defer cut.DBSnapshot.Close()

	result := &snapshotResult{
		lastCommittedRound: cut.Cursor - 1,
		validators:         cut.Validators,
		vertices:           cut.Vertices,
		trackerEntries:     cut.TrackerEntries,
		issuanceRateMicro:  cut.IssuanceRate,
		regimeState:        cut.Regime,
	}

	n := newFetchTestNode(t)
	n.cfg.Network, n.cfg.Listener = file, true
	if err := n.initSyncedConsensus(result); err != nil {
		t.Fatalf("init synced consensus: %v", err)
	}
	t.Cleanup(n.dag.Close)

	return n, result, cut.Cursor - 1
}

// replayFrom gives a node the vertices source has produced since its snapshot.
func replayFrom(source, n *Node) {
	cut := source.dag.ExportConsistentCut(100)
	defer cut.DBSnapshot.Close()

	for _, v := range cut.Vertices {
		n.dag.AddVertex(v.Data)
	}
}

// TestFoundersJudgeTheFirstEpochs joins without a checkpoint, from snapshots of each
// epoch. The founders vouch for the state as long as a node may still hold the committee
// of epoch 0. Past that the operator is asked for a checkpoint.
func TestFoundersJudgeTheFirstEpochs(t *testing.T) {
	for epoch, want := range []error{nil, nil, errNoTrustAnchor} {
		source := runningFounder(t, uint64(epoch))
		n, result, frontier := joinerOf(t, source, source.cfg.Network)
		if result.epoch != uint64(epoch) {
			t.Fatalf("fixture: snapshot of epoch %d, want %d", result.epoch, epoch)
		}

		waitForCommit(t, source.dag, source.dag.LastCommittedRound(), 2)
		replayFrom(source, n)

		if err := n.verifyJoin(result.epoch, frontier, 5*time.Second); !errors.Is(err, want) {
			t.Errorf("join from a snapshot of epoch %d: %v, want %v", epoch, err, want)
		}
	}
}

// TestJoinMayEndInALaterEpoch begins a join in the last epoch the founders vouch for, and
// ends it in the next, once the node has let the committee of epoch 0 go.
func TestJoinMayEndInALaterEpoch(t *testing.T) {
	source := runningFounder(t, lastFounderEpoch)
	n, result, frontier := joinerOf(t, source, source.cfg.Network)

	waitForEpoch(t, source, lastFounderEpoch+1)
	waitForCommit(t, source.dag, source.dag.LastCommittedRound(), 2)
	replayFrom(source, n)
	waitForEpoch(t, n, lastFounderEpoch+1)

	if _, held := n.dag.HoldersForEpoch(0); result.epoch != lastFounderEpoch || held {
		t.Fatalf("fixture: snapshot of epoch %d, committee of epoch 0 still held: %v", result.epoch, held)
	}
	if err := n.verifyJoin(result.epoch, frontier, 5*time.Second); err != nil {
		t.Errorf("join begun in epoch %d and ended in epoch %d: %v", result.epoch, n.dag.Epoch(), err)
	}
}

// TestForgedCommitteeCannotJudge joins from a source that runs a chain of its own, whose
// snapshot names its own committee for every epoch. The founders of the file are the ones
// asked. In epoch 0 the joiner does not even rebuild the source's state, the engine
// freezing the file's founders there; past it the state is the source's, and its committee
// does attest it, as the test checks.
func TestForgedCommitteeCannotJudge(t *testing.T) {
	for epoch := range uint64(lastFounderEpoch + 1) {
		forger := runningFounder(t, epoch)

		victim := newFetchTestNode(t)
		shortNetwork(t, victim)
		n, result, frontier := joinerOf(t, forger, victim.cfg.Network)
		if result.epoch != epoch {
			t.Fatalf("fixture: snapshot of epoch %d, want %d", result.epoch, epoch)
		}

		waitForCommit(t, forger.dag, forger.dag.LastCommittedRound(), 2)
		replayFrom(forger, n)

		if epoch > 0 {
			if err := n.awaitAnchorQuorum(forger.cfg.Network.Validators(), frontier, 5*time.Second); err != nil {
				t.Fatalf("fixture: the forged committee does not attest its own state: %v", err)
			}
		}
		if err := n.verifyJoin(result.epoch, frontier, 300*time.Millisecond); !errors.Is(err, errAnchorQuorum) {
			t.Errorf("epoch %d, forged committee: %v, want errAnchorQuorum", epoch, err)
		}
	}
}

// TestFounderResumesAsItLeft runs a founder, then starts it again over its own directory,
// with an upstream and without. It writes no second genesis, registers nothing, which an
// upstream nobody listens on would show, and goes live from where it stopped.
func TestFounderResumesAsItLeft(t *testing.T) {
	dir, key := t.TempDir(), testNodeKey(t)

	first, _ := newFetchTestNodeAt(t, dir, key)
	if err := first.runFound(); err != nil {
		t.Fatalf("start founder: %v", err)
	}
	waitForCommit(t, first.dag, 0, 2)
	validators, supply := first.dag.ValidatorSet().Len(), first.state.TotalSupply()
	first.Close()

	for _, upstream := range []string{"", "127.0.0.1:1"} {
		n, _ := newFetchTestNodeAt(t, dir, key)
		n.cfg.BootstrapAddr = upstream

		var err error
		if n.start, err = n.decideStart(); err != nil || n.start != startResume {
			t.Fatalf("upstream %q: start %v, %v, want a resume", upstream, n.start, err)
		}
		if err := n.resumeConsensus(); err != nil {
			t.Fatalf("upstream %q: %v", upstream, err)
		}
		round := n.dag.LastCommittedRound()

		logs := captureLogs(t)
		if err := n.goLive(); err != nil {
			t.Fatalf("upstream %q: %v", upstream, err)
		}
		waitForCommit(t, n.dag, round, 2)

		if round == 0 || n.dag.ValidatorSet().Len() != validators || n.state.TotalSupply() != supply {
			t.Errorf("upstream %q: resumed at round %d with %d validators and supply %d, want %d and %d",
				upstream, round, n.dag.ValidatorSet().Len(), n.state.TotalSupply(), validators, supply)
		}
		for _, name := range []string{"node.resumed", "node.ready"} {
			if len(eventsNamed(t, logs, name)) != 1 {
				t.Errorf("upstream %q: want one %s event", upstream, name)
			}
		}
		n.Close()
	}
}

// startNode creates a node the way the binary does and takes it live.
func startNode(t *testing.T, cfg *Config) *Node {
	t.Helper()

	n, err := NewNode(cfg)
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	t.Cleanup(func() { n.Close() })

	if err := n.goLive(); err != nil {
		t.Fatalf("start node: %v", err)
	}

	return n
}

// TestFounderThatLostItsDiskSyncs starts a founder over an empty directory, from another
// node of its network. It takes the state of the network, not the genesis of the file.
func TestFounderThatLostItsDiskSyncs(t *testing.T) {
	staying, lost := testNodeKey(t), testNodeKey(t)
	cfg := launchConfig(t, staying, genesis.Network{Founders: []genesis.Founder{
		founderEntry(t, staying, 1000*genesis.MinValidatorStake), founderEntry(t, lost, genesis.MinValidatorStake),
	}})
	upstream := startNode(t, cfg)
	waitForCommit(t, upstream.dag, 0, 2)

	again := *cfg
	again.PrivateKey, again.DataPath, again.BootstrapAddr = lost, filepath.Join(t.TempDir(), "data"), upstream.network.Addr()
	n := startNode(t, &again)

	if id, ok := consensus.AdoptedNetwork(n.storage); n.start != startSync || !ok || id != cfg.Network.ID() {
		t.Errorf("started by %v, adopted %v, want the state of the upstream", n.start, ok)
	}
	waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 2)
	if got := n.dag.ValidatorSet().Len(); got != 2 {
		t.Errorf("%d validators after the sync, want the 2 founders", got)
	}
}

// TestNodeThatIsNoFounderRegisters joins a network as a validator: it syncs, then enters
// the live set by registering, unlike a listener.
func TestNodeThatIsNoFounderRegisters(t *testing.T) {
	founder := testNodeKey(t)
	cfg := launchConfig(t, founder, genesis.Network{Founders: []genesis.Founder{founderEntry(t, founder, genesis.MinValidatorStake)}})
	upstream := startNode(t, cfg)

	joined := map[bool]consensus.Hash{}
	for _, listener := range []bool{true, false} {
		joining := *cfg
		joining.PrivateKey, joining.DataPath = testNodeKey(t), filepath.Join(t.TempDir(), "data")
		joining.BootstrapAddr, joining.Listener = upstream.network.Addr(), listener
		startNode(t, &joining)
		joined[listener] = deriveOwner(joining.PrivateKey)
	}

	for deadline := time.Now().Add(20 * time.Second); !upstream.dag.ValidatorSet().Contains(joined[false]); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the validator never entered the live set")
		}
	}
	if upstream.dag.ValidatorSet().Contains(joined[true]) {
		t.Error("the listener registered")
	}
}
