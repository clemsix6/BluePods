package main

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"os"

	"github.com/zeebo/blake3"

	"BluePods/internal/consensus"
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

	n.dag = consensus.New(
		n.storage,
		n.cfg.Network.Validators(),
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

	if err := n.seedGenesisState(); err != nil {
		return fmt.Errorf("seed genesis:\n%w", err)
	}

	n.dag.Start()

	return nil
}

// governedConsensusOpts returns what every construction path passes, synced or
// built from local state: the network-wide parameters, and the listener mode,
// which a restart must keep.
func (n *Node) governedConsensusOpts() []consensus.Option {
	var opts []consensus.Option

	if n.cfg.GossipFanout > 0 {
		opts = append(opts, consensus.WithGossipFanout(n.cfg.GossipFanout))
	}

	if n.cfg.Listener {
		opts = append(opts, consensus.WithListenerMode())
	}

	return opts
}

// seedGenesisState writes the state the network file describes, on a bootstrap node
// whose data directory is empty. It must run after initAggregation wires the coin store,
// and before Start.
//
// A directory that already holds the node's own state is left as it is: seeding it again
// would undo every balance change committed since genesis. One that holds anything else
// was left by a join that never proved its state, and a genesis written over it would
// make what remains of it the node's own.
func (n *Node) seedGenesisState() error {
	if !n.cfg.Bootstrap {
		return nil
	}

	if _, adopted := consensus.AdoptedNetwork(n.storage); adopted {
		logger.Info("genesis already written, resuming", "supply", n.state.TotalSupply())
		return nil
	}

	if !n.storage.Empty() {
		return errors.New("the data directory holds state this node never adopted, left by an unfinished join: join again, or start from an empty one")
	}

	is := n.cfg.Network.InitialState()
	n.dag.SeedGenesis(is, n.cfg.Network.ID())

	logger.Info("seeded genesis state", "coins", len(is.Coins), "supply", is.Supply, "bonded", is.Bonded)

	return nil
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
