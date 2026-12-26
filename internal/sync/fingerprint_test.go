package sync

import (
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// fingerprintTestPod is a placeholder system-pod ID for fingerprint tests; its
// value is irrelevant since no vertex is ever produced or validated.
var fingerprintTestPod = consensus.Hash{0xF9}

// generateTestKey generates a random ed25519 key pair for a fingerprint test DAG.
func generateTestKey(t *testing.T) ed25519.PrivateKey {
	t.Helper()

	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	return priv
}

// newFingerprintTestPair creates a fresh DAG and State pair backed by the same
// temporary storage (mirroring production wiring, where both share one
// storage.Storage), with an empty validator set. The DAG's commit and liveness
// loops are stopped via t.Cleanup.
func newFingerprintTestPair(t *testing.T) (*consensus.DAG, *state.State) {
	t.Helper()

	dag, st, _ := newFingerprintTestTrio(t)

	return dag, st
}

// newFingerprintTestTrio is newFingerprintTestPair with the shared storage
// handle, for the tests that must write keys the fingerprint is expected to
// ignore.
func newFingerprintTestTrio(t *testing.T) (*consensus.DAG, *state.State, *storage.Storage) {
	t.Helper()

	dir, err := os.MkdirTemp("", "fingerprint_test_*")
	if err != nil {
		t.Fatalf("mkdir temp: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })

	db, err := storage.New(filepath.Join(dir, "db"))
	if err != nil {
		t.Fatalf("create storage: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	pool := podvm.New()
	t.Cleanup(func() { pool.Close() })

	st := state.New(db, pool)

	dag := consensus.New(db, consensus.NewValidatorSet(nil), nil, fingerprintTestPod, 0, generateTestKey(t), st)
	t.Cleanup(func() { dag.Close() })

	return dag, st, db
}

// TestComputeFingerprint_StableAcrossIdleComputes verifies two computes with no
// state change in between are byte-identical.
func TestComputeFingerprint_StableAcrossIdleComputes(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	fp1 := ComputeFingerprint(dag, st)
	fp2 := ComputeFingerprint(dag, st)

	if fp1.Checksum != fp2.Checksum {
		t.Errorf("checksum changed with no state change: %x vs %x", fp1.Checksum, fp2.Checksum)
	}
}

// TestComputeFingerprint_SingletonContentHashedStandardNot verifies that
// mutating a singleton's content changes the checksum, while mutating a
// standard (replicated) object's content, with its tracker entry unchanged,
// does not: only the tracker entry (not holder-scoped content) represents a
// replicated object in the hash.
func TestComputeFingerprint_SingletonContentHashedStandardNot(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	var singletonID, standardID [32]byte
	singletonID[0] = 0x01
	standardID[0] = 0x02

	dag.TrackObject(singletonID, 1, 0, 0, 0, [32]byte{})
	dag.TrackObject(standardID, 1, 5, 0, 0, [32]byte{})

	st.SetObject(buildTestObjectWithReplication(singletonID, 1, []byte("v1"), 0))
	st.SetObject(buildTestObjectWithReplication(standardID, 1, []byte("v1"), 5))

	base := ComputeFingerprint(dag, st)

	// Mutating the singleton's content (tracker entry unchanged) must change
	// the checksum: singleton bytes are hashed directly.
	st.SetObject(buildTestObjectWithReplication(singletonID, 1, []byte("v2"), 0))

	afterSingletonEdit := ComputeFingerprint(dag, st)
	if afterSingletonEdit.Checksum == base.Checksum {
		t.Error("checksum unchanged after mutating a singleton's content")
	}

	// Revert the singleton, then mutate the standard object's content with its
	// tracker entry unchanged: the checksum must NOT change.
	st.SetObject(buildTestObjectWithReplication(singletonID, 1, []byte("v1"), 0))
	st.SetObject(buildTestObjectWithReplication(standardID, 1, []byte("completely different content"), 5))

	afterStandardEdit := ComputeFingerprint(dag, st)
	if afterStandardEdit.Checksum != base.Checksum {
		t.Error("checksum changed after mutating a standard object's content with its tracker entry unchanged")
	}
}

// TestComputeFingerprint_IdenticalTrackersSameFingerprint verifies two
// independent nodes that track the exact same objects — including parent
// kind, parent reference, and child count — converge on identical
// fingerprints. This is the join-scenario invariant the convergence check
// relies on: a founder and a joiner with the same tracker state must not
// diverge merely because they are different DAG/State instances.
func TestComputeFingerprint_IdenticalTrackersSameFingerprint(t *testing.T) {
	dagA, stA := newFingerprintTestPair(t)
	dagB, stB := newFingerprintTestPair(t)

	var parentID, childID [32]byte
	parentID[0] = 0x01
	childID[0] = 0x02

	for _, dag := range []*consensus.DAG{dagA, dagB} {
		dag.TrackObject(parentID, 1, 5, 100, 0, [32]byte{})
		dag.TrackObject(childID, 1, 5, 0, 1, parentID)
	}

	fpA := ComputeFingerprint(dagA, stA)
	fpB := ComputeFingerprint(dagB, stB)

	if fpA.Checksum != fpB.Checksum {
		t.Errorf("identical trackers produced different fingerprints: %x vs %x", fpA.Checksum, fpB.Checksum)
	}
}

// TestComputeFingerprint_ParentBitFlipChangesFingerprint verifies that
// re-pointing one tracked object's parent reference — a single bit flipped in
// the 32-byte parent, same object ID, version, replication, and fees before
// and after — changes the fingerprint. The object ID set and count never
// change here, isolating the parent bytes as the only varying term. Without
// this, the parent hierarchy could silently diverge between nodes while every
// other convergence-checked term stayed equal.
func TestComputeFingerprint_ParentBitFlipChangesFingerprint(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	var parentA, parentB, childID [32]byte
	parentA[0] = 0x01
	parentB = parentA
	parentB[31] ^= 0x01 // flip one bit in the last byte
	childID[0] = 0x02

	dag.TrackObject(childID, 1, 5, 0, 1, parentA)
	before := ComputeFingerprint(dag, st)

	dag.TrackObject(childID, 1, 5, 0, 1, parentB)
	after := ComputeFingerprint(dag, st)

	if before.Checksum == after.Checksum {
		t.Error("one-bit parent difference did not change the fingerprint")
	}
}

// TestComputeFingerprint_SupplyInvariantAtGenesis verifies the fingerprint's
// supply terms satisfy coins_total + total_bonded + deposits + fees_in_flight
// == total_supply on a freshly seeded genesis state: coins_total starts at the
// coins' balances and total_bonded at the founders' stakes, so the two sum exactly to total_supply with zero deposits and zero fees.
func TestComputeFingerprint_SupplyInvariantAtGenesis(t *testing.T) {
	dag, st := newFingerprintTestPair(t)

	params := consensus.DefaultFeeParams()
	dag.SetFeeSystem(st, &params, nil)

	var owner [32]byte
	owner[0] = 0x42

	network := &genesis.Network{
		Founders: []genesis.Founder{{Key: owner, Owner: genesis.Hex32{0x44}, Address: "192.0.2.1:9000", Stake: 300_000}},
		Coins:    []genesis.Coin{{Owner: owner, Amount: 700_000}, {Owner: genesis.Hex32{0x43}, Amount: 5}},
	}

	dag.ValidatorSet().AddWithStake(owner, network.Founders[0].Address, [48]byte{}, network.Founders[0].Stake, 0, false)
	dag.SeedGenesis(network.InitialState(), network.ID())

	fp := ComputeFingerprint(dag, st)

	sum := fp.CoinsTotal + fp.TotalBonded + fp.Deposits + fp.FeesInFlight
	if sum != fp.TotalSupply {
		t.Errorf("supply mismatch: coinsTotal(%d) + totalBonded(%d) + deposits(%d) + feesInFlight(%d) = %d, want totalSupply %d",
			fp.CoinsTotal, fp.TotalBonded, fp.Deposits, fp.FeesInFlight, sum, fp.TotalSupply)
	}
}

// TestComputeFingerprint_CoversEveryStartingCoin changes the starting coins one at a
// time, a founder's and another's. A coin whose balance escaped the fingerprint would
// let two nodes diverge without a word.
func TestComputeFingerprint_CoversEveryStartingCoin(t *testing.T) {
	dag, st := newFingerprintTestPair(t)
	params := consensus.DefaultFeeParams()
	dag.SetFeeSystem(st, &params, nil)

	network := &genesis.Network{Coins: []genesis.Coin{{Owner: genesis.Hex32{1}, Amount: 700}, {Owner: genesis.Hex32{2}, Amount: 5}}}
	dag.SeedGenesis(network.InitialState(), network.ID())
	last := ComputeFingerprint(dag, st).Checksum

	for i := range network.Coins {
		network.Coins[i].Amount++
		st.SetObject(network.InitialState().Coins[i])

		next := ComputeFingerprint(dag, st).Checksum
		if next == last {
			t.Errorf("the balance of starting coin %d is not in the fingerprint", i)
		}
		last = next
	}
}
