package consensus

import (
	"bytes"
	"fmt"
	"slices"
	"testing"

	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

// historyNode is a node a history is played on.
type historyNode struct {
	db    *storage.Storage // db holds everything a restart keeps
	state *state.State     // state holds the objects
	dag   *DAG             // dag is the consensus under test
	key   testValidator    // key is the node's own
	opts  []Option         // opts are the settings of the network
}

// open builds the node over its storage.
func (n *historyNode) open(vs *ValidatorSet, extra ...Option) {
	params := DefaultFeeParams()
	n.state = state.New(n.db, nil)
	n.dag = New(n.db, vs, nil, testSystemPod, 0, n.key.privKey, nil, append(slices.Clone(n.opts), extra...)...)
	n.dag.SetFeeSystem(n.state, &params, nil)
}

// restoredSet rebuilds a live validator set the way a starting node does.
func restoredSet(infos []*ValidatorInfo) *ValidatorSet {
	vs := NewValidatorSet(nil)
	for _, v := range infos {
		vs.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
		vs.SetRewardCoin(v.Pubkey, v.RewardCoin)
	}

	return vs
}

// restart closes the node and opens it over what it wrote.
func (n *historyNode) restart() {
	n.dag.Close()
	n.open(restoredSet(LoadLiveValidators(n.db)))
}

// resync replaces the node by one that joins from source's snapshot.
func (n *historyNode) resync(t *testing.T, source *historyNode) {
	t.Helper()

	cut := source.dag.ExportConsistentCut(100)
	defer cut.DBSnapshot.Close()

	n.dag.Close()
	n.db = newTestStorage(t)
	err := state.IterateObjects(cut.DBSnapshot, func(id [32]byte, data []byte) error {
		return n.db.Set(state.ObjectKey(id), bytes.Clone(data))
	})
	if err != nil {
		t.Fatal(err)
	}

	n.open(restoredSet(cut.Validators), WithImportData(cut.Vertices, cut.TrackerEntries),
		WithLastCommittedRound(cut.Cursor-1), WithSyncedRegimeState(cut.Regime), WithIssuanceRate(cut.IssuanceRate))
	n.state.SetTotalSupply(cut.Supply)
	n.state.SetCoinsTotal(cut.CoinsTotal)
	n.dag.AdoptState()
}

// commit plays one round: its vertices, then its operations, then the cursor. It returns
// the verdict on each operation.
func (n *historyNode) commit(t *testing.T, round uint64, vertices []lateVertex, ops []historyOp) []bool {
	t.Helper()

	n.db.Ledger().Begin()
	defer n.db.Ledger().Commit()

	var batch []Hash
	for _, v := range vertices {
		batch = append(batch, addDagVertex(t, n.dag, v.producer, v.round, []Hash{{v.copy, byte(v.round)}}))
	}
	n.dag.applyBatch(round, batch)

	var verdicts []bool
	for _, op := range ops {
		verdicts = append(verdicts, n.apply(t, op, round))
	}

	n.dag.advanceCommitCursor(round)
	n.dag.round.Store(round)

	return verdicts
}

// apply hands one operation to the handler a committed transaction reaches.
func (n *historyNode) apply(t *testing.T, op historyOp, round uint64) bool {
	t.Helper()

	purse := purseOf(op.actor)
	switch op.kind {
	case opBond:
		return n.dag.handleBond(buildStakeTx(t, op.actor, purse, "bond", op.amount))
	case opUnbond:
		return n.dag.handleUnbond(buildStakeTx(t, op.actor, purse, "unbond", op.amount))
	case opDelegate:
		return n.dag.handleDelegate(buildDelegateTx(t, op.actor, purse, op.validator, "delegate", op.amount, true))
	case opUndelegate:
		return n.dag.handleUndelegate(buildDelegateTx(t, op.actor, purse, op.validator, "undelegate", 0, false))
	case opLeave:
		atx := types.GetRootAsAttestedTransaction(buildDeregisterATX(t, op.validator, testSystemPod), 0)
		n.dag.handleDeregisterValidator(atx.Transaction(nil), round)
		return true
	default:
		paid := n.dag.strictDebit(purse, op.amount)
		if paid {
			n.dag.epochFees[n.dag.commitEpochForRound(round)] += op.amount
		}
		return paid
	}
}

// fingerprint returns every byte two nodes with the same history must share.
func (n *historyNode) fingerprint() string {
	var b bytes.Buffer
	fmt.Fprintf(&b, "epoch state %x\nsupply %d, coins %d\n", n.dag.encodeRegimeState(), n.state.TotalSupply(), n.state.CoinsTotal())
	fmt.Fprintf(&b, "validators %x\n", encodeLiveValidators(n.dag.validators))

	_ = state.IterateObjects(n.db, func(id [32]byte, data []byte) error {
		fmt.Fprintf(&b, "object %x %x\n", id, data)
		return nil
	})

	return b.String()
}

// purseOf returns the coin a participant spends from.
func purseOf(owner Hash) Hash {
	owner[31] ^= 0x01
	return owner
}

// rewardCoinOf returns the coin a validator designates for its rewards.
func rewardCoinOf(validator Hash) Hash {
	validator[31] ^= 0x02
	return validator
}

// describe writes what the node holds for every participant, as rewardModel.describe.
func (n *historyNode) describe(t *testing.T, h *history) string {
	t.Helper()

	balance := func(coin Hash) uint64 {
		if n.state.GetObject(coin) == nil {
			return 0
		}
		return coinBalance(t, n.state, coin)
	}

	var b bytes.Buffer
	for _, v := range h.validators {
		member, seated := n.dag.validators.Get(v.pubKey), n.dag.epochHolders.Contains(v.pubKey)
		fmt.Fprintf(&b, "%x: member %v, seat %v, reward coin %d\n", v.pubKey[:3], member != nil, seated, balance(rewardCoinOf(v.pubKey)))
		if member == nil {
			continue
		}
		fmt.Fprintf(&b, "  own stake %d, delegated %d\n", member.SelfStake, member.DelegatedTotal)
		for _, d := range h.delegators {
			position, _ := n.dag.readDelegationAmount(DelegationID(d, v.pubKey), v.pubKey)
			fmt.Fprintf(&b, "  position %d\n", position)
		}
	}
	for _, owner := range ascending(h.model.purses) {
		fmt.Fprintf(&b, "purse of %x: %d\n", owner[:3], balance(purseOf(owner)))
	}

	return b.String()
}
