package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/sync"
)

// syncTestProvider is a minimal sync.SnapshotProvider backed by a real storage
// snapshot, mirroring internal/sync's own manager_test.go provider: enough for
// CreateSnapshot to collect a real (empty) consistent cut.
type syncTestProvider struct {
	round  uint64           // round is the round the cut is taken at
	regime []byte           // regime is the epoch state the cut carries
	db     *storage.Storage // db is the storage the cut reads
}

// Round returns the mock provider's fixed round.
func (p *syncTestProvider) Round() uint64 { return p.round }

// ExportConsistentCut returns a cut whose cursor/round are the mock round and
// whose storage snapshot is a real, empty consistent view.
func (p *syncTestProvider) ExportConsistentCut(historyRounds uint64) consensus.ConsistentCut {
	return consensus.ConsistentCut{
		Cursor:     p.round,
		Round:      p.round,
		Regime:     p.regime,
		DBSnapshot: p.db.Snapshot(),
	}
}

// exportedRegime returns the epoch state a node in epoch 0 exports.
func exportedRegime(t *testing.T) []byte {
	t.Helper()

	db, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer db.Close()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	founders := consensus.NewValidatorSet([]consensus.Hash{{1}})
	dag := consensus.New(db, founders, nil, consensus.Hash{}, 0, key, nil, consensus.WithDeferredStart())
	defer dag.Close()

	_, regime := dag.ExportRegimeState()

	return regime
}

// TestRequestAndApplySnapshot_EmitsSnapshotApplied asserts sync.snapshot.applied fires
// carrying the applied round, a well-formed checksum, and the object count.
func TestRequestAndApplySnapshot_EmitsSnapshotApplied(t *testing.T) {
	buf := captureEvents(t)

	result, err := applySnapshotOverTheWire(t, exportedRegime(t))
	if err != nil {
		t.Fatalf("requestAndApplySnapshot: %v", err)
	}

	recs := eventsNamed(t, buf, events.EvSnapshotApplied)
	if len(recs) != 1 {
		t.Fatalf("want 1 %s event, got %d", events.EvSnapshotApplied, len(recs))
	}

	if recs[0]["round"] != float64(result.lastCommittedRound) {
		t.Errorf("round = %v, want %d", recs[0]["round"], result.lastCommittedRound)
	}

	checksum, ok := recs[0]["checksum"].(string)
	if !ok || len(checksum) != 64 {
		t.Errorf("checksum = %v, want 64-char hex string", recs[0]["checksum"])
	}

	if recs[0]["objects"] != float64(0) {
		t.Errorf("objects = %v, want 0 (empty snapshot)", recs[0]["objects"])
	}
}

// TestRequestAndApplySnapshot_RefusesBrokenRegime checks that a node does not go on with
// a snapshot whose epoch state is absent or cut: it would decide its rounds against
// another epoch's committee.
func TestRequestAndApplySnapshot_RefusesBrokenRegime(t *testing.T) {
	regime := exportedRegime(t)

	for name, broken := range map[string][]byte{"absent": nil, "cut": regime[:len(regime)-1]} {
		t.Run(name, func(t *testing.T) {
			if _, err := applySnapshotOverTheWire(t, broken); err == nil {
				t.Fatal("the snapshot was accepted")
			}
		})
	}
}

// applySnapshotOverTheWire runs requestAndApplySnapshot end to end over a real QUIC
// connection: a server node serves its snapshot manager's latest snapshot, which carries
// the given epoch state, and a client node requests and applies it.
func applySnapshotOverTheWire(t *testing.T, regime []byte) (*snapshotResult, error) {
	t.Helper()

	serverDir, err := os.MkdirTemp("", "sync_test_server_*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	defer os.RemoveAll(serverDir)

	serverDB, err := storage.New(serverDir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer serverDB.Close()

	provider := &syncTestProvider{round: 5, regime: regime, db: serverDB}
	snapManager := sync.NewSnapshotManager(serverDB, provider)
	snapManager.Start()
	defer snapManager.Stop()

	// Wait for the manager's initial snapshot (2s startup delay, see manager.go).
	time.Sleep(3 * time.Second)
	if data, _ := snapManager.Latest(); data == nil {
		t.Fatal("snapshot manager did not produce an initial snapshot")
	}

	_, serverKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate server key: %v", err)
	}

	server, err := network.NewNode(network.Config{PrivateKey: serverKey, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create server: %v", err)
	}
	defer server.Close()

	serving := &Node{network: server, snapManager: snapManager}
	serving.setupRequestHandlers()

	if err := server.Start(); err != nil {
		t.Fatalf("start server: %v", err)
	}

	_, clientKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate client key: %v", err)
	}

	client, err := network.NewNode(network.Config{PrivateKey: clientKey, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	defer client.Close()

	if err := client.Start(); err != nil {
		t.Fatalf("start client: %v", err)
	}

	peer, err := client.Connect(server.Addr())
	if err != nil {
		t.Fatalf("connect: %v", err)
	}

	clientDir, err := os.MkdirTemp("", "sync_test_client_*")
	if err != nil {
		t.Fatalf("temp dir: %v", err)
	}
	defer os.RemoveAll(clientDir)

	clientDB, err := storage.New(clientDir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	defer clientDB.Close()

	// The directory was adopted in a former life, which no snapshot may confirm.
	_ = clientDB.Set([]byte("m:adoptedNetwork"), make([]byte, 32))
	n := &Node{storage: clientDB, state: state.New(clientDB, nil)}

	result, err := n.requestAndApplySnapshot(peer)
	if _, ok := consensus.AdoptedNetwork(clientDB); ok {
		t.Error("the directory is still adopted once the snapshot is applied")
	}

	return result, err
}

// TestSyncedLiveSetIsTheSnapshots joins with a snapshot whose founder bonded since
// genesis and whose second validator registered since. The live set must be the
// snapshot's, reward coins included: a founder never registers again to repair its own,
// so a node without it would skip credits every other node applies.
func TestSyncedLiveSetIsTheSnapshots(t *testing.T) {
	src := syncSnapshotFromLiveNode(t)
	founder := *src.result.validators[0]
	founder.SelfStake += 5_000
	registrant := consensus.ValidatorInfo{
		Pubkey: consensus.Hash{0xAA}, QUICAddr: "192.0.2.1:9000", BLSPubkey: [48]byte{3},
		SelfStake: 1000, DelegatedTotal: 20, RewardCoin: consensus.Hash{0xBB},
	}
	src.result.validators = []*consensus.ValidatorInfo{&founder, &registrant}

	for name, listener := range map[string]bool{"validator": false, "listener": true} {
		t.Run(name, func(t *testing.T) {
			n := syncedJoiner(t, src)
			n.cfg.Listener = listener
			if err := n.initSyncedConsensus(src.result); err != nil {
				t.Fatalf("init consensus: %v", err)
			}
			n.dag.Close()

			for _, want := range src.result.validators {
				if got := n.dag.ValidatorSet().Get(want.Pubkey); !reflect.DeepEqual(got, want) {
					t.Errorf("validator %x = %+v, want %+v", want.Pubkey[:4], got, want)
				}
			}

			holders, ok := n.dag.HoldersForEpoch(0)
			if !ok || holders.Len() != 1 || holders.Get(founder.Pubkey).SelfStake != founder.SelfStake-5_000 {
				t.Error("the committee of epoch 0 is not the founders as the network started")
			}
		})
	}
}

// TestStorageDepositFollowsTheLiveSet creates an object before and after a registration in
// epoch 0, then after a restart. The deposit stamped on it is a share of the live
// validators, as the fee debited at commit is, and not of the committee of the epoch. A
// node that restarted stamps the same one, or its state leaves the network's.
func TestStorageDepositFollowsTheLiveSet(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	n, stop := openLoneFounder(t, dir, key)

	requireDeposit := func(when string, salt byte, live int) {
		t.Helper()
		want := consensus.StorageDeposit(1, live, n.feeParams().StorageFee, n.feeParams().IndexEntryFee)
		if got := depositOfNewObject(t, n, salt); got != want {
			t.Errorf("%s: deposit %d, want %d", when, got, want)
		}
	}

	requireDeposit("founder alone", 1, 1)

	n.dag.ValidatorSet().AddWithStake(consensus.Hash{0xAA}, "192.0.2.1:9000", [48]byte{3}, 1000, 0, false)
	requireDeposit("after a registration", 2, 2)

	waitForCommit(t, n.dag, n.dag.LastCommittedRound(), 2) // a round begun before the registration may not carry it
	stop()

	n, _ = openLoneFounder(t, dir, key)
	if holders, ok := n.dag.HoldersForEpoch(0); !ok || holders.Len() != 1 {
		t.Fatal("fixture: the registrant entered the committee, which the deposit could then follow")
	}
	requireDeposit("after a restart", 3, 2)
}

// depositOfNewObject executes the creation of an object kept by one holder and returns
// the deposit stamped on it. The salt tells two creations apart.
func depositOfNewObject(t *testing.T, n *Node, salt byte) uint64 {
	t.Helper()

	owner := deriveOwner(n.cfg.PrivateKey)
	args := append(bytes.Clone(owner[:]), 1, 0) // one replica
	args = append(args, 1, 0, 0, 0, salt)       // one byte of metadata
	coin := genesis.GenesisCoinID(owner)

	var deposit uint64
	created := false
	n.state.SetOnObjectCreated(func(_ [32]byte, _ uint64, _ uint16, fees uint64, _ byte, _ [32]byte) {
		deposit, created = fees, true
	})
	atx := genesis.BuildAttestedTx(n.cfg.PrivateKey, n.systemPod, "create_object", args, []uint16{1}, 1000, coin[:])
	if err := n.state.Execute(atx); err != nil {
		t.Fatalf("create object: %v", err)
	}
	if !created {
		t.Fatal("no object was created")
	}

	return deposit
}

// TestSyncedConsensus_WiresTheSharedStateSeams pins, for a validator and for a
// listener, the seams a joining node commits through: the index manager, isHolder,
// the attestation handler, and the fee system's coin store. A listener produces
// nothing, but it COMMITS the same ordered log: it applies the same declared
// operations, prices leases from the same governed parameters, stamps the same
// storage deposits and anchors the same index root in the snapshots it serves.
// Without this wiring it would revert every domain operation validators apply and
// stamp zero-fee deposits — a node class that permanently diverges while looking
// healthy.
func TestSyncedConsensus_WiresTheSharedStateSeams(t *testing.T) {
	for name, listener := range map[string]bool{"validator": false, "listener": true} {
		t.Run(name, func(t *testing.T) {
			src := syncSnapshotFromLiveNode(t)
			result := src.result

			n := syncedJoiner(t, src)
			n.cfg.Listener = listener

			// A marker only the fee system's coin store can read back: the DAG
			// reports 0 when none is wired.
			n.state.SetTotalSupply(4242)

			if err := n.initSyncedConsensus(result); err != nil {
				t.Fatalf("init consensus: %v", err)
			}
			defer n.dag.Close()

			if n.idxManager == nil {
				t.Error("no index manager: this node anchors (0, zero root) in everything it produces or serves")
			}
			if n.isHolder == nil {
				t.Error("no isHolder: execution and storage sharding are unwired")
			}
			if n.attHandler == nil {
				t.Error("no attestation handler")
			}

			// The fee system: the coin store fees are debited from, wired in the
			// same step that gives the state layer its storage-deposit
			// parameters and the resolver its epoch source.
			if got := n.dag.TotalSupply(); got != 4242 {
				t.Errorf("dag.TotalSupply() = %d, want 4242: no coin store wired, so this node debits no fee and stamps zero-fee deposits", got)
			}
		})
	}
}

// TestJoin_StopsOnAnUnreadableCommittee checks a node handed a snapshot whose epoch state
// is cut short does not join on it.
func TestJoin_StopsOnAnUnreadableCommittee(t *testing.T) {
	src := syncSnapshotFromLiveNode(t)
	src.result.regimeState = src.result.regimeState[:len(src.result.regimeState)/8]

	n := syncedJoiner(t, src)
	err := n.initSyncedConsensus(src.result)
	defer n.dag.Close()

	if err == nil || !strings.Contains(err.Error(), "frozen committee is truncated") {
		t.Fatalf("joined on an epoch state cut short: error %v", err)
	}
}
