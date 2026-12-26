package consensus

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/index"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// newGenesisNetwork builds a network of n founders with unequal stakes and coins, and
// one more coin whose owner is no founder. It goes through the file, so it has the
// fingerprint of one. The key is the first founder's.
func newGenesisNetwork(t *testing.T, n int) (*genesis.Network, ed25519.PrivateKey) {
	t.Helper()

	vals, _ := seededValidatorSet(n)
	file := genesis.Network{Name: "genesis", BornAt: 1, EpochLength: genesis.MinEpochLength}

	for i, v := range vals {
		founder, err := genesis.NewFounder(v.privKey, genesis.Hex32{0xA0, byte(i)}, fmt.Sprintf("192.0.2.1:%d", 9000+i), genesis.MinValidatorStake+uint64(i))
		if err != nil {
			t.Fatalf("founder: %v", err)
		}
		file.Founders = append(file.Founders, founder)
		file.Coins = append(file.Coins, genesis.Coin{Owner: founder.Owner, Amount: 500 + uint64(i)})
	}
	file.Coins = append(file.Coins, genesis.Coin{Owner: genesis.Hex32{0xEE}, Amount: 7_000})

	data, err := json.Marshal(file)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	network, err := genesis.ParseNetwork(data)
	if err != nil {
		t.Fatalf("parse network: %v", err)
	}

	return network, vals[0].privKey
}

// openGenesisNode boots a founder of the network over dir, wired and not started, the
// way cmd/node does.
func openGenesisNode(t *testing.T, dir string, network *genesis.Network, key ed25519.PrivateKey) *crashNode {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}

	params := DefaultFeeParams()
	n := &crashNode{db: db, st: state.New(db, nil), idx: index.NewManager()}
	n.dag = New(db, network.Validators(), &mockBroadcaster{}, testSystemPod, 0, key, nil,
		WithEpochLength(network.EpochLength), WithFeeParams(&params), WithDomainStore(n.st), WithIndexer(n.idx), WithDeferredStart())
	n.dag.SetFeeSystem(n.st, &params, nil)

	return n
}

// TestGenesisIsOneWrite kills a founder before its genesis and after every write it
// takes. The next start finds nothing at all, and seeds everything, or finds the whole
// genesis. Restarted again, it still holds the same.
func TestGenesisIsOneWrite(t *testing.T) {
	for _, founders := range []int{1, 4} {
		t.Run(fmt.Sprintf("%d_founders", founders), func(t *testing.T) {
			network, key := newGenesisNetwork(t, founders)
			dir := t.TempDir()

			n := openGenesisNode(t, dir, network, key)
			n.dag.SeedGenesis(network.InitialState(), network.ID())
			want := n.fullState(t)
			n.close(t)

			writes := readLog(t, dir)
			if len(writes) != 1 {
				t.Errorf("genesis took %d writes, want 1: %v", len(writes), writes)
			}

			for i, write := range append([]logWrite{{keys: "nothing"}}, writes...) {
				killed := cutLog(t, dir, write.end)
				restartAfterGenesis(t, killed, network, key, want, i == 0, write.keys)
				restartAfterGenesis(t, killed, network, key, want, false, write.keys+", then restarted")
			}
		})
	}
}

// restartAfterGenesis starts a founder over a directory a kill left behind, seeding it
// only when it is empty, and checks that it ends up with the whole genesis.
func restartAfterGenesis(t *testing.T, dir string, network *genesis.Network, key ed25519.PrivateKey, want map[string]string, empty bool, after string) {
	t.Helper()

	n := openGenesisNode(t, dir, network, key)
	defer n.close(t)

	id, adopted := AdoptedNetwork(n.db)
	if n.db.Empty() != empty || adopted == empty || (adopted && id != network.ID()) {
		t.Errorf("killed after %s: empty %v, adopted %v as %x", after, n.db.Empty(), adopted, id[:4])
	}
	if n.db.Empty() {
		n.dag.SeedGenesis(network.InitialState(), network.ID())
	}

	if diff := diffState(want, n.fullState(t)); diff != "" {
		t.Errorf("killed after %s: not the whole genesis: %s", after, diff)
	}
	n.requireSupplyBalances(t)
}

// TestGenesisHoldsTheFile checks what a restart right after genesis finds, against the
// file rather than against the node that wrote it.
func TestGenesisHoldsTheFile(t *testing.T) {
	for _, founders := range []int{1, 4} {
		t.Run(fmt.Sprintf("%d_founders", founders), func(t *testing.T) {
			network, key := newGenesisNetwork(t, founders)
			dir := t.TempDir()

			seeded := openGenesisNode(t, dir, network, key)
			seeded.dag.SeedGenesis(network.InitialState(), network.ID())
			seeded.close(t)

			n := openGenesisNode(t, dir, network, key)
			defer n.close(t)

			var coins, bonded uint64
			for _, c := range network.Coins {
				coins += c.Amount
				n.requireStartingCoin(t, c)
			}
			for _, f := range network.Founders {
				bonded += f.Stake
			}

			if got := n.st.CoinsTotal(); got != coins {
				t.Errorf("coins total %d, want %d", got, coins)
			}
			if got := n.st.TotalSupply(); got != coins+bonded || n.dag.totalBonded() != bonded {
				t.Errorf("supply %d with %d bonded, want %d with %d", got, n.dag.totalBonded(), coins+bonded, bonded)
			}
			if got := len(n.dag.tracker.Export()); got != len(network.Coins) {
				t.Errorf("%d objects tracked, want the %d coins", got, len(network.Coins))
			}

			infos, persisted := loadLiveValidators(n.db)
			if !persisted || string(encodeLiveValidators(newLiveSet(infos))) != string(encodeLiveValidators(network.Validators())) {
				t.Errorf("%d live validators on disk, want the founders with their stake, address, BLS key and coin", len(infos))
			}
			if n.dag.lastCommitted != 0 {
				t.Errorf("round %d is next, want round 0 still to be decided", n.dag.lastCommitted)
			}
		})
	}
}

// requireStartingCoin checks that a coin of the file is stored, tracked under its
// owner's key, and present in the index.
func (n *crashNode) requireStartingCoin(t *testing.T, c genesis.Coin) {
	t.Helper()

	id := genesis.GenesisCoinID(c.Owner)
	if balance, err := readCoinBalance(n.st.GetObject(id)); err != nil || balance != c.Amount {
		t.Errorf("coin of %x holds %d (%v), want %d", c.Owner[:4], balance, err, c.Amount)
	}
	if kind, parent, tracked := n.dag.tracker.getParent(id); !tracked || kind != keyRootKind || parent != Hash(c.Owner) {
		t.Errorf("coin of %x: tracked %v under %d/%x", c.Owner[:4], tracked, kind, parent[:4])
	}

	before := n.idx.Root()
	n.idx.RemoveObject(id)
	if n.idx.Root() == before {
		t.Errorf("coin of %x is not in the index", c.Owner[:4])
	}
	n.idx.ApplyEdge(id, keyRootKind, c.Owner)
}

// TestRoundZeroIsDecidedAfterGenesis restarts a lone founder killed right after its
// genesis and lets it run. Round 0 must be decided on its own, like any other, and not
// only swept into the batch of the next one.
func TestRoundZeroIsDecidedAfterGenesis(t *testing.T) {
	network, key := newGenesisNetwork(t, 1)
	dir := t.TempDir()

	seeded := openGenesisNode(t, dir, network, key)
	seeded.dag.SeedGenesis(network.InitialState(), network.ID())
	seeded.close(t)

	buf := captureEvents(t)
	n := openGenesisNode(t, dir, network, key)
	n.dag.Start()
	for deadline := time.Now().Add(10 * time.Second); n.dag.LastCommittedRound() < 2; time.Sleep(commitCheckInterval) {
		if time.Now().After(deadline) {
			t.Fatal("the founder commits nothing")
		}
	}
	n.dag.Close()
	defer n.db.Close()

	recs := eventsNamed(t, buf, events.EvAnchorCommitted)
	if len(recs) == 0 || recs[0]["round"] != float64(0) {
		t.Errorf("the first of %d decided rounds is not round 0", len(recs))
	}
}

// TestGenesisIsAnnouncedOnce checks the event a founder leaves in its journal.
func TestGenesisIsAnnouncedOnce(t *testing.T) {
	network, key := newGenesisNetwork(t, 4)
	is := network.InitialState()
	dir := t.TempDir()
	buf := captureEvents(t)

	n := openGenesisNode(t, dir, network, key)
	n.dag.SeedGenesis(is, network.ID())
	n.close(t)
	openGenesisNode(t, dir, network, key).close(t)

	id := network.ID()
	recs := eventsNamed(t, buf, events.EvGenesisSeeded)
	if len(recs) != 1 {
		t.Fatalf("%d %s events, want 1", len(recs), events.EvGenesisSeeded)
	}
	if recs[0]["network"] != hex.EncodeToString(id[:]) || recs[0]["founders"] != float64(4) || recs[0]["supply"] != float64(is.Supply) {
		t.Errorf("event %v does not describe the network", recs[0])
	}
}
