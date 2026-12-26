package main

import (
	"crypto/ed25519"
	"fmt"
	"os"

	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/storage"
)

// initStorage initializes the Pebble storage.
func (n *Node) initStorage() error {
	dbPath := n.cfg.DataPath + "/db"

	if err := os.MkdirAll(n.cfg.DataPath, 0755); err != nil {
		return fmt.Errorf("create data directory:\n%w", err)
	}

	db, err := storage.New(dbPath)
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
	opts := append(n.appendEpochOpts(n.governedConsensusOpts()), n.committedStateOpts()...)

	// Restart: the live set is the one of the last committed round, or total_bonded
	// and every stake and reward coin would fall back to what they were at genesis.
	if live := consensus.LoadLiveValidators(n.storage); len(live) > 0 {
		opts = append(opts, consensus.WithSyncedValidators(live))
	}

	n.dag = consensus.New(
		n.storage,
		n.founders(),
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
	n.initAggregation()
	n.seedGenesisState()
	n.dag.Start()

	return nil
}

// founders returns the committee of epoch 0: the one the network file names. Without
// a file, a bootstrap node founds a network of one, itself, with the stake and reward
// coin its genesis seeds. A node that joins without a file has no founders to give,
// and cannot follow epoch 0.
func (n *Node) founders() *consensus.ValidatorSet {
	if n.cfg.Network != nil {
		return n.cfg.Network.Validators()
	}

	set := consensus.NewValidatorSet(nil)
	if !n.cfg.Bootstrap {
		return set
	}

	is := genesis.BuildInitialState(n.genesisConfig(), deriveOwner(n.cfg.PrivateKey))

	var blsKey [48]byte
	copy(blsKey[:], is.BLS)

	set.AddWithStake(is.Pubkey, is.QUIC, blsKey, is.SelfStake, 0, false)
	set.SetRewardCoin(is.Pubkey, is.CoinID)

	return set
}

// governedConsensusOpts returns the parameters shared by every construction path
// that produces.
func (n *Node) governedConsensusOpts() []consensus.Option {
	var opts []consensus.Option

	if n.cfg.GossipFanout > 0 {
		opts = append(opts, consensus.WithGossipFanout(n.cfg.GossipFanout))
	}

	return opts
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
// rebuilt from durable state by initConsensus, so SeedGenesisValidator runs
// merge-safe: it back-fills the founder's address but leaves the restored self-stake
// and reward coin untouched, seeding their genesis values only where the founder has
// no live stake.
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

// appendEpochOpts adds epoch options if configured.
func (n *Node) appendEpochOpts(opts []consensus.Option) []consensus.Option {
	if n.cfg.EpochLength > 0 {
		opts = append(opts, consensus.WithEpochLength(n.cfg.EpochLength))
	}

	if n.cfg.MaxChurnPerEpoch > 0 {
		opts = append(opts, consensus.WithMaxChurnPerEpoch(n.cfg.MaxChurnPerEpoch))
	}

	return opts
}
