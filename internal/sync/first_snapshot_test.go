package sync

import (
	"context"
	"crypto/ed25519"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"testing"
	"testing/synctest"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// openLoneFounder opens a network of one, seeded and not started, with the snapshot
// manager it serves joining nodes from.
func openLoneFounder(t *testing.T) (*consensus.DAG, *SnapshotManager) {
	t.Helper()

	db, err := storage.New(t.TempDir())
	if err != nil {
		t.Fatalf("storage: %v", err)
	}
	t.Cleanup(func() { db.Close() })

	key := generateTestKey(t)
	owner := genesis.Hex32(key.Public().(ed25519.PublicKey))
	file := &genesis.Network{
		Founders: []genesis.Founder{{Key: owner, Owner: genesis.Hex32{0x44}, Address: "192.0.2.1:9000", Stake: genesis.MinValidatorStake}},
		Coins:    []genesis.Coin{{Owner: owner, Amount: 700}, {Owner: genesis.Hex32{0x44}}},
	}

	st := state.New(db, nil)
	params := consensus.DefaultFeeParams()
	dag := consensus.New(db, file.Validators(), nil, fingerprintTestPod, 0, key, nil, consensus.WithEpochLength(1000), consensus.WithDeferredStart())
	t.Cleanup(func() { dag.Close() })
	dag.SetFeeSystem(st, &params, nil)
	dag.SeedGenesis(file.InitialState(), file.ID())

	return dag, NewSnapshotManager(db, dag)
}

// TestNoSnapshotBeforeTheFirstDecidedRound asks a founder for snapshots from before its
// first round on. A snapshot cannot say that no round was decided: one cut then would
// have the joiner skip round 0, which the rest of the network decides. The first one
// served credits the founder with every round it says is decided, round 0 included.
func TestNoSnapshotBeforeTheFirstDecidedRound(t *testing.T) {
	dag, manager := openLoneFounder(t)

	manager.createSnapshot()
	if data, _ := manager.Latest(); data != nil {
		t.Error("a snapshot was cut while no round is decided")
	}

	dag.Start()
	var data []byte
	for deadline := time.Now().Add(10 * time.Second); data == nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("no snapshot once rounds are decided")
		}
		manager.createSnapshot()
		data, _ = manager.Latest()
	}

	raw, err := DecompressSnapshot(data)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := types.GetRootAsSnapshot(raw, 0)
	if got, want := loneRoundsProduced(t, ExtractRegimeState(snapshot)), snapshot.LastCommittedRound()+1; got != want {
		t.Errorf("the founder is credited %d rounds, want %d: rounds 0 to %d", got, want, want-1)
	}
}

// loneRoundsProduced reads, in the epoch state of a network of one, the rounds its
// founder is credited with in epoch 0.
func loneRoundsProduced(t *testing.T, regime []byte) uint64 {
	t.Helper()

	// The state is the epoch, then length-prefixed records: three holder sets, five
	// member sets, the fees, and the rounds produced.
	rest := regime[8:]
	for range 3 + 5 + 1 {
		rest = rest[4+binary.BigEndian.Uint32(rest):]
	}
	record := rest[4 : 4+binary.BigEndian.Uint32(rest)]

	const oneEpochOneProducer = 4 + 8 + 4 + 4 + 32 + 8
	if len(record) != oneEpochOneProducer {
		return 0
	}

	return binary.BigEndian.Uint64(record[len(record)-8:])
}

// youngPeer refuses the first requests for a snapshot, as a node that has none does:
// the stream ends without an answer.
type youngPeer struct {
	refusals int    // refusals is how many requests go unanswered
	refusal  error  // refusal is what the requester sees of one
	response []byte // response is the answer to the next ones
	asked    int    // asked counts the requests received
}

// Request implements Requester.
func (p *youngPeer) Request(context.Context, []byte) ([]byte, error) {
	p.asked++
	if p.asked <= p.refusals {
		return nil, p.refusal
	}

	return p.response, nil
}

// TestRequestSnapshot_AsksAgain joins peers that have no snapshot yet. The joiner waits
// for the first one, no longer than for a slow answer, and gives up at once on any other
// failure.
func TestRequestSnapshot_AsksAgain(t *testing.T) {
	compressed, err := CompressSnapshot([]byte("snapshot bytes"))
	if err != nil {
		t.Fatal(err)
	}
	response := append([]byte{network.MsgTagGetSnapshotResp}, compressed...)
	none := fmt.Errorf("read response:\n%w", io.EOF)

	for name, tc := range map[string]struct {
		peer  youngPeer     // peer is the node asked
		ok    bool          // ok is whether the joiner gets the snapshot
		asked int           // asked is how many times it asks, zero for any number above one
		wait  time.Duration // wait is the longest it may take
	}{
		"a snapshot at once":   {youngPeer{response: response}, true, 1, 0},
		"a snapshot later":     {youngPeer{refusals: 3, refusal: none, response: response}, true, 4, requestTimeout},
		"never a snapshot":     {youngPeer{refusals: 1 << 30, refusal: none}, false, 0, requestTimeout},
		"a broken connection":  {youngPeer{refusals: 1, refusal: errors.New("closed"), response: response}, false, 1, 0},
		"a malformed snapshot": {youngPeer{response: []byte{network.MsgTagGetSnapshotResp, 1}}, false, 1, 0},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				start := time.Now()
				data, err := RequestSnapshot(&tc.peer)

				if (err == nil) != tc.ok || (tc.ok && string(data) != "snapshot bytes") {
					t.Errorf("got %q, %v", data, err)
				}
				if tc.asked != 0 && tc.peer.asked != tc.asked || tc.asked == 0 && tc.peer.asked < 2 {
					t.Errorf("asked %d times, want %d", tc.peer.asked, tc.asked)
				}
				if took := time.Since(start); took > tc.wait {
					t.Errorf("took %s, want at most %s", took, tc.wait)
				}
			})
		})
	}
}
