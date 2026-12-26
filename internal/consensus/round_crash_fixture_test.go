package consensus

import (
	"crypto/ed25519"
	"encoding/binary"
	"fmt"
	"testing"

	flatbuffers "github.com/google/flatbuffers/go"
	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/index"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/types"
)

const (
	// crashEpochLength keeps several epoch boundaries inside a short history, so
	// cuts fall inside reward settlement, removals and the domain sweep too.
	crashEpochLength = 4

	// crashTopRound is the last round of the history every node replays.
	crashTopRound = 18

	// crashStake is each committee member's genesis self-stake.
	crashStake = 1_000_000

	// crashCoin is the genesis balance of every coin.
	crashCoin = 500_000
)

// crashWorld is the fixed history every node of the crash test replays: the
// committee, the funded ledger, and one signed vertex per validator and round.
type crashWorld struct {
	committee []testValidator        // committee are the genesis validators producing every vertex
	alice     testValidator          // alice is a user owning coins and plain objects
	bob       testValidator          // bob is a second user, who also delegates
	joiner    testValidator          // joiner registers, then leaves, as a fifth validator
	versions  map[Hash]uint64        // versions tracks the version the next transaction must cite, per object
	rounds    [][]scenarioVertex     // rounds holds the vertices of each round, in producer order
	txs       map[[2]int][]byte      // txs maps (round, producer index) to the attested transaction it carries
	reasons   map[Hash]FailReason    // reasons maps each transaction meant to fail to its reason
	params    FeeParams              // params are the governed fee parameters every node runs
	coins     map[Hash]testValidator // coins maps each genesis coin to its owner
}

// crashObject derives a fixed object ID from a readable name.
func crashObject(name string) Hash {
	return Hash(blake3.Sum256([]byte("crash-object/" + name)))
}

// newCrashWorld builds the history once: the same bytes are replayed by the node
// that never crashes and by every node that does.
func newCrashWorld(t *testing.T) *crashWorld {
	t.Helper()

	w := &crashWorld{
		alice:    newTestValidator(),
		bob:      newTestValidator(),
		joiner:   newTestValidator(),
		versions: make(map[Hash]uint64),
		txs:      make(map[[2]int][]byte),
		reasons:  make(map[Hash]FailReason),
		params:   DefaultFeeParams(),
		coins:    make(map[Hash]testValidator),
	}
	w.params.GraceEpochs = 1

	for i := 0; i < 4; i++ {
		v := newTestValidator()
		w.committee = append(w.committee, v)
		w.coins[crashObject(fmt.Sprintf("reward-%d", i))] = v
		w.coins[crashObject(fmt.Sprintf("stake-%d", i))] = v
	}
	for name, owner := range map[string]testValidator{
		"alice-gas": w.alice, "alice-coin": w.alice, "bob-gas": w.bob, "bob-coin": w.bob,
	} {
		w.coins[crashObject(name)] = owner
	}

	w.scheduleTransactions(t)
	w.buildVertices(t)

	return w
}

// scheduleTransactions places transactions of every kind that mutates committed
// state: pod execution, declared operations, staking, delegation, and validator
// membership. Within a round no two transactions touch the same object, because
// the order inside a round follows the vertex hashes.
func (w *crashWorld) scheduleTransactions(t *testing.T) {
	t.Helper()

	aliceGas, bobGas := crashObject("alice-gas"), crashObject("bob-gas")
	a, b, c := crashObject("a"), crashObject("b"), crashObject("c")
	validator := w.committee[1]
	stakeCoin, rewardCoin := crashObject("stake-1"), crashObject("reward-1")
	target := w.committee[2].pubKey
	amount := func(n uint64) []byte { return binary.LittleEndian.AppendUint64(nil, n) }

	split := func(round, producer int, coin string, owner testValidator, gas Hash) {
		w.pod(round, producer, owner, gas, "split", amount(1_000), []uint16{0}, crashObject(coin))
	}

	split(1, 0, "alice-coin", w.alice, aliceGas)
	w.ops(1, 1, w.alice, aliceGas, []Hash{b}, genesis.DeclaredOp{Kind: reparentOp, ObjectID: b[:], TargetKind: objectParentKind, Target: a[:]})
	w.pod(1, 2, validator, rewardCoin, bondFunc, amount(5_000), nil, stakeCoin)
	w.pod(1, 3, w.bob, bobGas, delegateFunc, append(target[:], amount(7_000)...), nil, crashObject("bob-coin"))

	w.ops(2, 0, w.alice, aliceGas, nil, registerOp("alpha", a, 1))
	w.ops(2, 1, w.bob, bobGas, nil, registerOp("beta", crashObject("bob-coin"), 20))
	split(2, 2, "alice-coin", w.alice, aliceGas)

	w.ops(3, 0, w.alice, aliceGas, []Hash{c}, genesis.DeclaredOp{Kind: deleteOp, ObjectID: c[:]})
	split(3, 1, "bob-coin", w.bob, bobGas)

	split(5, 0, "alice-coin", w.alice, aliceGas)
	w.txs[[2]int{5, 1}] = w.registration(t)
	w.pod(5, 2, validator, rewardCoin, unbondFunc, amount(2_000), nil, stakeCoin)

	w.pod(6, 0, w.bob, bobGas, undelegateFunc, target[:], nil, crashObject("bob-coin"))
	w.ops(6, 1, w.bob, bobGas, nil, deleteDomainOp("beta"))
	w.ops(6, 2, w.alice, aliceGas, nil, deleteDomainOp("nobody's"))
	w.meantToFail(6, 2, FailOps)

	w.pod(7, 0, w.alice, aliceGas, "nothing", nil, []uint16{0})
	w.meantToFail(7, 0, FailRevert)
	w.txs[[2]int{7, 1}] = w.signedATX(7, w.alice, testSystemPod, "touch", nil, nil, aliceGas, []Hash{crashObject("shared")}, nil, w.sharedBody())

	w.txs[[2]int{9, 0}] = genesis.WrapInATX(genesis.BuildDeregisterValidatorRawTx(w.joiner.privKey, testSystemPod, crashTerms(9)))
	split(9, 1, "alice-coin", w.alice, aliceGas)

	w.ops(10, 0, w.alice, aliceGas, []Hash{b}, genesis.DeclaredOp{Kind: reparentOp, ObjectID: b[:], TargetKind: keyRootKind, Target: w.alice.pubKey[:]})
	split(14, 0, "bob-coin", w.bob, bobGas)
}

// meantToFail records that the transaction placed there must fail for reason.
func (w *crashWorld) meantToFail(round, producer int, reason FailReason) {
	tx := types.GetRootAsAttestedTransaction(w.txs[[2]int{round, producer}], 0).Transaction(nil)
	w.reasons[toHash(tx.HashBytes())] = reason
}

// sharedBody is alice's replicated object as its holders store it at genesis.
func (w *crashWorld) sharedBody() []byte {
	return replicatedBody(crashObject("shared"), w.alice.pubKey, 0, borshBytes("shared"))
}

// registration builds the joiner's register_validator transaction, carrying a BLS
// key it proves possession of.
func (w *crashWorld) registration(t *testing.T) []byte {
	key := testRegistrationBLSKey(t, w.joiner.pubKey)

	return genesis.WrapInATX(genesis.BuildRegisterValidatorRawTx(
		w.joiner.privKey, testSystemPod, "127.0.0.1:9", key.PublicKeyBytes(), key.ProveKeyPossession(w.joiner.pubKey), Hash{}, crashTerms(5),
	))
}

// crashTerms are the terms of a transaction produced in the given round. It may
// commit until the next epoch, so the history also crosses the boundaries where the
// nodes forget it.
func crashTerms(round int) genesis.Terms {
	return genesis.Terms{ValidUntil: uint64(round)/crashEpochLength + 1}
}

// pod schedules a system-pod call mutating the given objects.
func (w *crashWorld) pod(round, producer int, sender testValidator, gas Hash, fn string, args []byte, created []uint16, mutable ...Hash) {
	w.txs[[2]int{round, producer}] = w.signedATX(round, sender, testSystemPod, fn, args, created, gas, mutable, nil)
}

// ops schedules a transaction of declared protocol operations.
func (w *crashWorld) ops(round, producer int, sender testValidator, gas Hash, mutable []Hash, ops ...genesis.DeclaredOp) {
	w.txs[[2]int{round, producer}] = w.signedATX(round, sender, Hash{}, "", nil, nil, gas, mutable, ops)
}

// signedATX builds a genuinely signed transaction citing the current version of
// every object it mutates, and advances those versions as its commit will. attached
// are the copies of the replicated objects it names.
func (w *crashWorld) signedATX(round int, sender testValidator, pod Hash, fn string, args []byte, created []uint16, gas Hash, mutable []Hash, ops []genesis.DeclaredOp, attached ...[]byte) []byte {
	refs := make([]genesis.ObjectRefData, len(mutable))
	for i, id := range mutable {
		refs[i] = genesis.ObjectRefData{ID: id, Version: w.versions[id]}
		w.versions[id]++
	}

	terms := crashTerms(round)
	body := genesis.BuildUnsignedTxBytesSponsored(sender.pubKey[:], pod, fn, args, created, w.params.MinGas, gas[:], refs, nil, terms, nil, ops)
	hash := blake3.Sum256(body)
	sig := ed25519.Sign(sender.privKey, hash[:])

	builder := flatbuffers.NewBuilder(1024)
	txOff := genesis.BuildTxTableSponsored(builder, sender.pubKey[:], pod, fn, args, created, w.params.MinGas, gas[:], hash, sig, refs, nil, terms, nil, nil, ops)

	return finishRigATX(builder, txOff, attached, genuineProofs(attached...))
}

// buildVertices links every round to the whole previous one, so each round is
// decided as soon as the rounds certifying it are there.
func (w *crashWorld) buildVertices(t *testing.T) {
	t.Helper()

	var parents []Hash
	for round := 0; round <= crashTopRound; round++ {
		var layer []scenarioVertex
		var hashes []Hash

		for i, v := range w.committee {
			var data []byte
			if atx, ok := w.txs[[2]int{round, i}]; ok {
				data = buildTestVertexWithTx(t, v, uint64(round), parents, 0, atx)
			} else {
				data = buildTestVertex(t, v, uint64(round), parents, 0)
			}

			hash := toHash(types.GetRootAsVertex(data, 0).HashBytes())
			layer = append(layer, scenarioVertex{data: data, hash: hash, round: uint64(round), producer: v.pubKey})
			hashes = append(hashes, hash)
		}

		w.rounds = append(w.rounds, layer)
		parents = hashes
	}
}

// crashPod stands in for the WASM runtime: it performs the storage writes a coin
// split performs through the real state layer, fails for a function that does not
// exist, and does nothing for other calls.
type crashPod struct {
	node *crashNode // node is the node executing the call
}

// Execute applies one attested transaction.
func (p *crashPod) Execute(atxBytes []byte) error {
	tx := types.GetRootAsAttestedTransaction(atxBytes, 0).Transaction(nil)
	switch string(tx.FunctionName()) {
	case "split":
	case "nothing":
		return fmt.Errorf("no such function")
	default:
		return nil
	}

	coin, _ := firstMutableRefID(tx)
	amount, _ := decodeStakeAmount(tx.ArgsBytes())
	data := p.node.st.GetObject(coin)

	balance, err := readCoinBalance(data)
	if err != nil || balance < amount {
		return fmt.Errorf("cannot split %d out of %d: %v", amount, balance, err)
	}

	owner := toHash(tx.SenderBytes())
	created := Hash(types.CreatedObjectID([32]byte(tx.HashBytes()), 0))
	params := p.node.world.params
	deposit := StorageDeposit(0, p.node.dag.validators.Len(), params.StorageFee, params.IndexEntryFee)

	p.node.st.SetObject(writeCoinBalance(data, balance-amount))
	p.node.st.SetObject(buildTestCoinObject(created, amount, owner, 0))
	p.node.dag.TrackObject(created, 0, 0, deposit, keyRootKind, owner, [32]byte{})

	return nil
}

// crashNode is one node over one data directory, with its background loops held
// back so the test alone decides when a round is committed.
type crashNode struct {
	world *crashWorld      // world is the history the node replays
	db    *storage.Storage // db is the node's storage
	st    *state.State     // st is the real state layer over db
	idx   *index.Manager   // idx is the authenticated index
	dag   *DAG             // dag is the consensus engine
}

// openCrashNode boots a node over dir the way cmd/node does: the live validator
// set comes from disk when a round was ever committed there, else from genesis.
func openCrashNode(t *testing.T, w *crashWorld, dir string) *crashNode {
	t.Helper()

	db, err := storage.New(dir)
	if err != nil {
		t.Fatalf("open storage: %v", err)
	}

	n := &crashNode{world: w, db: db, st: state.New(db, nil), idx: index.NewManager()}
	n.dag = New(db, w.liveValidators(db), &mockBroadcaster{}, testSystemPod, 0, newTestValidator().privKey, &crashPod{node: n},
		WithListenerMode(), WithEpochLength(crashEpochLength), WithFeeParams(&w.params),
		WithDomainStore(n.st), WithIndexer(n.idx), WithThermostat(testThermostatParams()),
		WithDeferredStart(),
	)

	n.st.SetEpochSource(n.dag.LiveEpoch)
	n.dag.SetFeeSystem(n.st, &w.params, func([32]byte, int) []Hash { return nil })
	n.dag.SetOnObjectDeleted(n.st.DeleteObject)
	n.dag.SetOnObjectReparented(n.st.ReparentObject)

	if _, resumed := n.dag.store.loadCommitCursor(); !resumed {
		n.dag.commitMu.Lock()
		for _, v := range w.committee {
			n.dag.recordCommittedMember(v.pubKey, 0)
		}
		n.dag.commitMu.Unlock()
	}

	return n
}

// close shuts the node down cleanly.
func (n *crashNode) close(t *testing.T) {
	t.Helper()

	n.dag.Close()
	if err := n.db.Close(); err != nil {
		t.Fatalf("close storage: %v", err)
	}
}

// liveValidators restores the validator set persisted in db, or builds the
// genesis committee when no round was committed yet.
func (w *crashWorld) liveValidators(db *storage.Storage) *ValidatorSet {
	vs := NewValidatorSet(nil)

	if infos := LoadLiveValidators(db); infos != nil {
		for _, v := range infos {
			vs.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
			vs.SetRewardCoin(v.Pubkey, v.RewardCoin)
		}
		return vs
	}

	for i, v := range w.committee {
		vs.AddWithStake(v.pubKey, "", [48]byte{}, crashStake, 0, false)
		vs.SetRewardCoin(v.pubKey, crashObject(fmt.Sprintf("reward-%d", i)))
	}

	return vs
}

// seedLedger writes the genesis ledger: the coins, three singletons of alice's with
// their deposits, a replicated object of hers without one, and the supply counters
// that account for them.
func (n *crashNode) seedLedger() {
	for id, owner := range n.world.coins {
		n.st.SetObject(buildTestCoinObject(id, crashCoin, owner.pubKey, 0))
		n.dag.TrackObject(id, 0, 0, 0, keyRootKind, owner.pubKey, [32]byte{})
	}

	const deposit = 1_025
	objects := []string{"a", "b", "c"}
	for _, name := range objects {
		n.st.SetObject(buildTestCoinObject(crashObject(name), 0, n.world.alice.pubKey, 0))
		n.dag.TrackObject(crashObject(name), 0, 0, deposit, keyRootKind, n.world.alice.pubKey, [32]byte{})
	}

	n.st.SetObject(n.world.sharedBody())
	n.dag.TrackObject(crashObject("shared"), 0, 3, 0, keyRootKind, n.world.alice.pubKey, trackedContentHash(n.world.sharedBody()))

	coins := uint64(len(n.world.coins)) * crashCoin
	n.st.SetCoinsTotal(coins)
	n.st.SetTotalSupply(coins + uint64(len(n.world.committee))*crashStake + uint64(len(objects))*deposit)
}

// receive stores the vertices of one round, as gossip delivers them. A vertex the
// node already holds is ignored.
func (n *crashNode) receive(round int) {
	for _, v := range n.world.rounds[round] {
		n.dag.store.add(v.data, v.hash, v.round, v.producer)
	}
}

// commit decides every round it can, calling after each one with the lock held.
func (n *crashNode) commit(after func()) {
	n.dag.commitMu.Lock()
	defer n.dag.commitMu.Unlock()

	for n.dag.commitNextRound() {
		after()
	}
}
