package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"

	"github.com/zeebo/blake3"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// reasonDataFormat is the node.stopping reason for a start over a data directory that
// another version of the node wrote.
const reasonDataFormat = "data_format"

// initStorage opens the data directory.
func (n *Node) initStorage() error {
	db, err := storage.OpenDirectory(n.cfg.DataPath)
	if errors.Is(err, storage.ErrOtherFormat) {
		events.NodeStopping(reasonDataFormat)
	}
	if err != nil {
		return fmt.Errorf("init storage:\n%w", err)
	}

	n.storage = db

	return nil
}

// initPodVM initializes the WASM runtime pool with the system pod.
func (n *Node) initPodVM() error {
	pool := podvm.New()

	wasmBytes, err := os.ReadFile(n.cfg.SystemPodPath)
	if err != nil {
		pool.Close()
		return fmt.Errorf("read system pod WASM:\n%w", err)
	}

	// Use blake3 hash as system pod ID
	n.systemPod = blake3.Sum256(wasmBytes)

	if _, err := pool.Load(wasmBytes, &n.systemPod); err != nil {
		pool.Close()
		return fmt.Errorf("load system pod:\n%w", err)
	}

	n.podPool = pool

	return nil
}

// initState initializes the transaction executor.
func (n *Node) initState() error {
	n.state = state.New(n.storage, n.podPool)
	n.state.SetSystemPod(n.systemPod)

	return nil
}

// initNetwork initializes the P2P network node.
func (n *Node) initNetwork() error {
	netCfg := network.Config{
		PrivateKey: n.cfg.PrivateKey,
		ListenAddr: n.cfg.QUICAddress,
	}

	node, err := network.NewNode(netCfg)
	if err != nil {
		return fmt.Errorf("init network:\n%w", err)
	}

	n.network = node

	return nil
}

// initConsensus initializes the DAG consensus engine.
func (n *Node) initConsensus() error {
	validators := n.buildValidatorSet()
	opts := append(n.buildConsensusOpts(), n.committedStateOpts()...)

	n.dag = consensus.New(
		n.storage,
		validators,
		n.network,
		n.systemPod,
		0, // epoch
		n.cfg.PrivateKey,
		n.state,
		opts...,
	)
	go n.processCommitted()

	// Wire missing-ancestor recovery (bootstrap construction site). Every construction
	// path must do this, or a decided anchor whose ancestry never gossips stalls.
	n.dag.SetVertexFetcher(n.newVertexFetcher())

	n.setupValidatorCallback()
	n.initAggregation(validators)
	n.seedGenesisState()
	n.dag.Start()

	return nil
}

// buildValidatorSet creates the initial validator set. On a restart over an existing
// data directory it rebuilds the LIVE set from the durable snapshot persisted with the
// commit cursor, so total_bonded and every validator's stake and reward-coin
// designation survive; only a fresh start falls back to the bare local identity.
func (n *Node) buildValidatorSet() *consensus.ValidatorSet {
	pubKey := n.cfg.PrivateKey.Public().(ed25519.PublicKey)

	var hash consensus.Hash
	copy(hash[:], pubKey)

	// Restart: rebuild the live validator set from durable state — the local
	// equivalent of the sync path's buildValidatorSetFromSnapshot.
	if restored := restoreValidatorSet(consensus.LoadLiveValidators(n.storage)); restored != nil {
		return restored
	}

	if n.cfg.Bootstrap {
		// Bootstrap validator must be in set BEFORE first vertex for validation
		return consensus.NewValidatorSet([]consensus.Hash{hash})
	}

	return consensus.NewValidatorSet(nil)
}

// restoreValidatorSet rebuilds a live validator set from validators persisted with the
// commit cursor, or nil when none were persisted (a fresh chain). Each validator is
// restored with every field the set carries, mirroring buildValidatorSetFromSnapshot:
// RewardCoin is set explicitly because AddWithStake omits it, and dropping it — or any
// other field — would fork the convergence fingerprint on restart.
func restoreValidatorSet(infos []*consensus.ValidatorInfo) *consensus.ValidatorSet {
	if len(infos) == 0 {
		return nil
	}

	vs := consensus.NewValidatorSet(nil)
	for _, v := range infos {
		vs.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
		vs.SetRewardCoin(v.Pubkey, v.RewardCoin)
	}

	return vs
}

// buildConsensusOpts creates the consensus options for a DAG built from local
// state: a genesis bootstrap, or a node resuming over committed state it owns
// (resume.go). The governed parameters below belong to both — a resuming node
// that dropped them would run a different production threshold, fanout and
// epoch schedule from the network it is rejoining, which is a fork, not a
// tuning difference.
func (n *Node) buildConsensusOpts() []consensus.Option {
	if n.cfg.Bootstrap {
		return n.bootstrapConsensusOpts()
	}

	return n.appendEpochOpts(n.governedConsensusOpts())
}

// governedConsensusOpts returns what every construction path passes, synced or
// built from local state: the network-wide parameters, and the listener mode,
// which a restart must keep.
func (n *Node) governedConsensusOpts() []consensus.Option {
	opts := []consensus.Option{consensus.WithMinValidators(n.cfg.MinValidators)}

	if n.cfg.GossipFanout > 0 {
		opts = append(opts, consensus.WithGossipFanout(n.cfg.GossipFanout))
	}

	if n.cfg.Listener {
		opts = append(opts, consensus.WithListenerMode())
	}

	return opts
}

// bootstrapConsensusOpts adds what only the genesis node carries. Genesis is
// seeded as state after the fee system is wired (seedGenesisState), not
// injected as transactions, so the BLS key is derived here rather than waiting
// for initAggregation: the seed needs it.
func (n *Node) bootstrapConsensusOpts() []consensus.Option {
	blsKey, err := aggregation.DeriveFromED25519(n.cfg.PrivateKey)
	if err != nil {
		logger.Warn("failed to derive BLS key for genesis", "error", err)
		return nil
	}

	n.blsKey = blsKey

	return n.appendEpochOpts(append(n.governedConsensusOpts(), consensus.WithBootstrap()))
}

// genesisConfig builds the genesis configuration for the bootstrap node.
// GenesisStake defaults to a tenth of the mint (with a small floor) so the
// founding validator has non-zero stake-weighted quorum weight. The founder's BLS
// key is not passed: BuildInitialState derives it from the private key here, so
// genesis can only ever seed a key the founder holds.
func (n *Node) genesisConfig() genesis.Config {
	stake := n.cfg.InitialMint / 10
	if stake == 0 {
		stake = n.cfg.InitialMint
	}

	return genesis.Config{
		PrivateKey:   n.cfg.PrivateKey,
		InitialMint:  n.cfg.InitialMint,
		GenesisStake: stake,
		QUICAddress:  n.cfg.QUICAddress,
		SystemPodID:  n.systemPod,
	}
}

// seedGenesisState seeds the initial ledger state on the bootstrap node. It must
// run after initAggregation wires SetFeeSystem so the coin store is available.
//
// The ledger (the reserve coin, total_supply, coins_total) is seeded only once:
// a bootstrap node restarting over its own data directory must not re-seed it,
// or it overwrites every balance change committed since genesis. The guard is
// the genesis coin's presence in state. On a restart the live validator set is
// rebuilt from durable state by buildValidatorSet, so SeedGenesisValidator runs
// merge-safe: it back-fills the founder's address and committed membership but
// leaves the restored self-stake and reward coin untouched, seeding their genesis
// values only on a fresh chain where the founder has no live stake yet.
func (n *Node) seedGenesisState() {
	if !n.cfg.Bootstrap {
		return
	}

	owner := deriveOwner(n.cfg.PrivateKey)
	is := genesis.BuildInitialState(n.genesisConfig(), owner)

	if n.state.GetObject(genesis.GenesisCoinID(owner)) != nil {
		n.dag.SeedGenesisValidator(is)
		logger.Info("genesis ledger already seeded; skipped re-seed on restart",
			"supply", n.state.TotalSupply(),
		)
		return
	}

	n.dag.SeedGenesis(is)

	logger.Info("seeded genesis state",
		"supply", is.Supply,
		"self_stake", is.SelfStake,
	)
}

// deriveOwner returns the 32-byte owner pubkey from an Ed25519 private key.
func deriveOwner(priv ed25519.PrivateKey) [32]byte {
	var owner [32]byte
	copy(owner[:], priv.Public().(ed25519.PublicKey))

	return owner
}

// appendEpochOpts adds epoch and transition options if configured.
func (n *Node) appendEpochOpts(opts []consensus.Option) []consensus.Option {
	if n.cfg.EpochLength > 0 {
		opts = append(opts, consensus.WithEpochLength(n.cfg.EpochLength))
	}

	if n.cfg.MaxChurnPerEpoch > 0 {
		opts = append(opts, consensus.WithMaxChurnPerEpoch(n.cfg.MaxChurnPerEpoch))
	}

	if n.cfg.TransitionGrace > 0 {
		opts = append(opts, consensus.WithTransitionGrace(n.cfg.TransitionGrace))
	}

	if n.cfg.TransitionBuffer > 0 {
		opts = append(opts, consensus.WithTransitionBuffer(n.cfg.TransitionBuffer))
	}

	return opts
}
