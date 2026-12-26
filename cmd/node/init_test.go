package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// loneFounderCoin is the starting coin of the founder of loneNetwork.
const loneFounderCoin = 900_000

// testBirth is the birth date of the networks of these tests, fixed so that a key gives
// always the same file.
const testBirth uint64 = 1_700_000_000_000

// loneNetwork returns the network whose only founder owns the given key. It goes through
// the file, so it has the fingerprint of one, always the same for a key.
func loneNetwork(t *testing.T, key ed25519.PrivateKey) *genesis.Network {
	t.Helper()

	return fileNetwork(t, genesis.Network{Founders: []genesis.Founder{founderEntry(t, key, genesis.MinValidatorStake)}})
}

// ownerOf returns the owner key of the founder owning the node key: a key of its own,
// always the same for a node key.
func ownerOf(key ed25519.PrivateKey) [32]byte {
	return blake3.Sum256(append([]byte("owner"), key.Seed()...))
}

// founderEntry returns the entry a founder gives of itself.
func founderEntry(t *testing.T, key ed25519.PrivateKey, stake uint64) genesis.Founder {
	t.Helper()

	founder, err := genesis.NewFounder(key, ownerOf(key), "192.0.2.1:9000", stake)
	if err != nil {
		t.Fatalf("founder: %v", err)
	}

	return founder
}

// fileNetwork completes a network and reads it back from its file. Each founder's node key
// gets a starting coin, and its owner an empty one.
func fileNetwork(t *testing.T, described genesis.Network) *genesis.Network {
	t.Helper()

	described.Name = "test"
	described.BornAt = testBirth
	if described.EpochLength == 0 {
		described.EpochLength = genesis.MinEpochLength
	}
	for _, f := range described.Founders {
		described.Coins = append(described.Coins,
			genesis.Coin{Owner: f.Key, Amount: loneFounderCoin}, genesis.Coin{Owner: f.Owner})
	}

	data, err := json.Marshal(described)
	if err != nil {
		t.Fatalf("marshal network: %v", err)
	}

	network, err := genesis.ParseNetwork(data)
	if err != nil {
		t.Fatalf("parse network: %v", err)
	}

	return network
}

// bootstrapTestNode builds the storage, state and dag of the founder of a network of
// one the way buildConsensus does, without the network layer, genesis included when dir
// is empty. db is opened at dir; the caller closes it (directly, or by building a fresh
// session over the same dir to simulate a restart).
func bootstrapTestNode(t *testing.T, dir string, privKey ed25519.PrivateKey) (*Node, *storage.Storage) {
	t.Helper()

	n, db := unstartedTestNode(t, dir, privKey)
	n.dag.Start()

	return n, db
}

// unstartedTestNode is bootstrapTestNode before Start: the node produces and commits
// nothing yet.
func unstartedTestNode(t *testing.T, dir string, privKey ed25519.PrivateKey) (*Node, *storage.Storage) {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("storage: %v", err)
	}

	blsKey, err := aggregation.DeriveFromED25519(privKey)
	if err != nil {
		t.Fatalf("derive BLS key: %v", err)
	}

	st := state.New(db, nil)

	systemPod := consensus.Hash{0x01, 0x02, 0x03}

	n := &Node{
		cfg:       &Config{PrivateKey: privKey, Network: loneNetwork(t, privKey)},
		storage:   db,
		state:     st,
		blsKey:    blsKey,
		systemPod: systemPod,
		stats:     newStats(),
		txIndex:   newTxStatusIndex(),
	}

	// Mirror buildConsensus: every consensus-visible seam — the domain registry,
	// the governed fee parameters and the index manager — is installed as a
	// construction option, before New starts the commit loop.
	n.dag = consensus.New(db, n.cfg.Network.Validators(), nil, systemPod, 0, privKey, nil, n.consensusOptions()...)

	// The coin store the genesis writes through. The parameters are the same
	// allocation the option above carries.
	n.dag.SetFeeSystem(st, n.feeParams(), nil)

	if start, err := n.decideStart(); err != nil {
		t.Fatalf("decide start: %v", err)
	} else if start == startFound {
		n.dag.SeedGenesis(n.cfg.Network.InitialState(), n.cfg.Network.ID())
	}

	return n, db
}

// openConsensus builds and starts the engine of a node over its own data directory, the
// way the node decides itself: from the state it holds, or from the network file.
func openConsensus(t *testing.T, n *Node) {
	t.Helper()

	start, err := n.decideStart()
	if err != nil {
		t.Fatalf("decide start: %v", err)
	}

	switch start {
	case startResume:
		err = n.resumeConsensus()
	case startFound:
		err = n.foundConsensus()
	default:
		t.Fatal("the node would sync: it has no engine to open")
	}

	if err != nil {
		t.Fatalf("open the engine: %v", err)
	}
}

// networkOf describes a network whose founders are the given validators, for a node that
// joins them.
func networkOf(founders *consensus.ValidatorSet) *genesis.Network {
	network := &genesis.Network{}
	for _, v := range founders.All() {
		network.Founders = append(network.Founders, genesis.Founder{
			Key:     genesis.Hex32(v.Pubkey),
			Owner:   blake3.Sum256(v.Pubkey[:]),
			Address: v.QUICAddr,
			BLSKey:  v.BLSPubkey,
			Stake:   v.SelfStake,
		})
	}

	return network
}

// TestFounderStartsFromTheFile starts the first founder of a file that names another
// one and a coin of a third key. What the node holds is the file's, and its own.
func TestFounderStartsFromTheFile(t *testing.T) {
	n := newFetchTestNode(t)
	other := genesis.Founder{Key: genesis.Hex32{2}, Owner: genesis.Hex32{4}, BLSKey: genesis.Hex48{2}, Address: "192.0.2.3:9000", Stake: 30}
	file := n.cfg.Network
	file.Founders = append(file.Founders, other)
	file.Coins = append(file.Coins, genesis.Coin{Owner: other.Owner, Amount: 7}, genesis.Coin{Owner: genesis.Hex32{3}, Amount: 11})

	openConsensus(t, n)
	defer n.dag.Close()

	want := file.Validators()
	for _, v := range want.All() {
		if got := n.dag.ValidatorSet().Get(v.Pubkey); !reflect.DeepEqual(got, v) {
			t.Errorf("founder %x is %+v, want %+v", v.Pubkey[:4], got, v)
		}
	}
	for _, c := range file.Coins {
		if got := coinBalanceFor(t, n.state, genesis.GenesisCoinID(c.Owner)); got != c.Amount {
			t.Errorf("coin of %x holds %d, want %d", c.Owner[:4], got, c.Amount)
		}
	}
	if id, ok := consensus.AdoptedNetwork(n.storage); !ok || id != file.ID() {
		t.Errorf("adopted %x, %v, want the file's network", id[:4], ok)
	}
}

// TestNodeRequiresANetworkFile starts a node without one, in every mode.
func TestNodeRequiresANetworkFile(t *testing.T) {
	for name, cfg := range map[string]*Config{
		"alone": {}, "joining": {BootstrapAddr: "192.0.2.1:9000"}, "listening": {Listener: true},
	} {
		cfg.DataPath = t.TempDir()
		if n, err := NewNode(cfg); err == nil || !strings.Contains(err.Error(), "--network") {
			t.Errorf("%s: started as %v with error %v, want a refusal naming the flag", name, n, err)
		}
	}
}

// coinBalanceFor reads a coin object's little-endian balance directly, mirroring
// the consensus package's private readCoinBalance (not exported outside it).
func coinBalanceFor(t *testing.T, st *state.State, id [32]byte) uint64 {
	t.Helper()

	data := st.GetObject(id)
	if data == nil {
		t.Fatalf("coin %x not found", id[:4])
	}

	obj := types.GetRootAsObject(data, 0)
	content := obj.ContentBytes()
	if len(content) < 8 {
		t.Fatalf("coin content too short: %d bytes", len(content))
	}

	return binary.LittleEndian.Uint64(content[:8])
}

// buildCoinWithBalance serializes a singleton Coin object, mirroring the
// genesis package's private buildGenesisCoin, so the test can simulate spend
// activity between two starts without depending on
// unexported helpers of another package.
func buildCoinWithBalance(id, owner [32]byte, balance uint64) []byte {
	content := make([]byte, 8)
	binary.LittleEndian.PutUint64(content, balance)

	b := flatbuffers.NewBuilder(256)
	idVec := b.CreateByteVector(id[:])
	ownerVec := b.CreateByteVector(owner[:])
	contentVec := b.CreateByteVector(content)

	types.ObjectStart(b)
	types.ObjectAddId(b, idVec)
	types.ObjectAddVersion(b, 1)
	types.ObjectAddOwner(b, ownerVec)
	types.ObjectAddReplication(b, 0)
	types.ObjectAddContent(b, contentVec)
	types.ObjectAddKind(b, types.ObjectKindCoin)
	types.ObjectAddFees(b, 0)
	b.Finish(types.ObjectEnd(b))

	return b.FinishedBytes()
}

// TestSeedGenesisState_RestartDoesNotReseedLedger simulates a founder
// restarting over its own data directory: genesis is written on first boot,
// activity changes the reserve coin balance and the supply counters, and the
// node "restarts" (storage is closed and reopened at the same path, with a
// fresh state and dag built over it). The reserve coin balance and the supply counters must be left exactly
// as activity left them — a re-seed would silently roll them back to their
// genesis values. The founder must still have its stake, which nothing moved.
func TestSeedGenesisState_RestartDoesNotReseedLedger(t *testing.T) {
	dir := t.TempDir()
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	// First boot: seeds the ledger and the validator.
	n1, db1 := bootstrapTestNode(t, dir, privKey)

	owner := deriveOwner(privKey)
	coinID := genesis.GenesisCoinID(owner)

	genesisBalance := coinBalanceFor(t, n1.state, coinID)
	genesisSupply := n1.state.TotalSupply()
	if genesisBalance == 0 || genesisSupply == 0 {
		t.Fatalf("test misconfigured: genesis balance=%d supply=%d must be nonzero", genesisBalance, genesisSupply)
	}

	// Simulate activity since genesis: spend part of the reserve coin and burn
	// some supply, so the persisted state diverges from the genesis-seed values.
	const spent = 12345
	spentBalance := genesisBalance - spent
	n1.state.SetObject(buildCoinWithBalance(coinID, owner, spentBalance))
	n1.state.SubSupply(spent)
	n1.state.SubCoins(spent)
	spentSupply := n1.state.TotalSupply()

	// Stop the first session's background production loop before closing its
	// storage handle, or it panics trying to write to closed storage.
	n1.dag.Close()
	if err := db1.Close(); err != nil {
		t.Fatalf("close first session storage: %v", err)
	}

	// Restart: fresh storage handle, state, and dag over the same data directory.
	n2, db2 := bootstrapTestNode(t, dir, privKey)
	defer db2.Close()
	defer n2.dag.Close()

	if got := coinBalanceFor(t, n2.state, coinID); got != spentBalance {
		t.Errorf("reserve coin balance after restart = %d, want %d (unchanged by re-seed)", got, spentBalance)
	}
	if got := n2.state.TotalSupply(); got != spentSupply {
		t.Errorf("total_supply after restart = %d, want %d (unchanged by re-seed)", got, spentSupply)
	}

	// Nothing moved the founder's stake either.
	info := n2.dag.ValidatorSet().Get(owner)
	if info == nil {
		t.Fatal("founder missing from validator set after restart")
	}
	if want := n2.cfg.Network.Founders[0].Stake; info.SelfStake != want {
		t.Errorf("founder self-stake after restart = %d, want %d (unchanged)", info.SelfStake, want)
	}
}

// TestSeedGenesisState_TracksReserveCoin verifies that seeding the genesis
// ledger registers the reserve coin in the object tracker, exactly like every
// transaction-driven object-creation path does (state.applyCreatedObjects
// notifies the tracker for every created object). Tracker-derived aggregates
// (locked deposits, tracked-object counts) and the fingerprint's
// singleton-content hashing both key off tracker membership, so an untracked
// reserve coin silently drops out of both.
func TestSeedGenesisState_TracksReserveCoin(t *testing.T) {
	dir := t.TempDir()
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	n, db := bootstrapTestNode(t, dir, privKey)
	defer db.Close()
	defer n.dag.Close()

	owner := deriveOwner(privKey)
	coinID := genesis.GenesisCoinID(owner)

	var found *consensus.ObjectTrackerEntry
	for _, e := range n.dag.ExportTrackerEntries() {
		if e.ID == consensus.Hash(coinID) {
			entry := e
			found = &entry

			break
		}
	}

	if found == nil {
		t.Fatalf("reserve coin %x not present in the object tracker after genesis seeding", coinID[:4])
	}
	if found.Version != 0 {
		t.Errorf("reserve coin tracked version = %d, want 0", found.Version)
	}
	if found.Replication != 0 {
		t.Errorf("reserve coin tracked replication = %d, want 0 (singleton)", found.Replication)
	}
	if found.Fees != 0 {
		t.Errorf("reserve coin tracked fees = %d, want 0 (no storage deposit)", found.Fees)
	}
}

// TestConsensusWaitsForItsWiring checks a node decides nothing until it is started.
// A round decided before the fee system is wired would charge no fee on this node,
// while every other node charges it.
func TestConsensusWaitsForItsWiring(t *testing.T) {
	_, privKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	n, db := unstartedTestNode(t, t.TempDir(), privKey)
	defer db.Close()

	// Several times the idle timeout that makes a founder alone produce, so a loop
	// already running would have decided its first round.
	time.Sleep(2 * time.Second)
	if produced, decided := n.dag.Round(), n.dag.LastCommittedRound(); produced != 0 || decided != 0 {
		t.Errorf("before it is started, the node produced round %d and decided up to round %d", produced, decided)
	}

	n.dag.Start()
	defer n.dag.Close()
	waitForCommit(t, n.dag, 0, 1)
}
