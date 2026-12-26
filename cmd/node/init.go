package main

import (
	"crypto/ed25519"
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

	// The pod's identity is the hash of its bytes, and the network's nodes must all
	// run the same one.
	n.systemPod = blake3.Sum256(wasmBytes)
	if n.systemPod != n.cfg.Network.SystemPod {
		pool.Close()
		return fmt.Errorf("system pod %s hashes to %x and the network file names %x: pass --system-pod with the pod of this network",
			n.cfg.SystemPodPath, n.systemPod, n.cfg.Network.SystemPod)
	}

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

// resumeConsensus builds and starts the engine of a node over the state its data
// directory already holds.
func (n *Node) resumeConsensus() error {
	if err := n.buildConsensus(); err != nil {
		return err
	}

	n.dag.Start()

	return nil
}

// foundConsensus builds the engine of a founder over an empty data directory, writes
// the state the network file describes and starts. The genesis comes after the build,
// which wires the coin store it goes through, and before any loop runs.
func (n *Node) foundConsensus() error {
	if err := n.buildConsensus(); err != nil {
		return err
	}

	is := n.cfg.Network.InitialState()
	n.dag.SeedGenesis(is, n.cfg.Network.ID())
	logger.Info("seeded genesis state", "coins", len(is.Coins), "supply", is.Supply, "bonded", is.Bonded)

	n.dag.Start()

	return nil
}

// buildConsensus builds the consensus engine and everything it is wired to, and leaves
// its loops to an explicit Start. Every way of starting goes through it, a listener's
// included: a listener produces nothing, but it commits the same ordered log, and any
// setting or wiring it lacked would lead it to a state no validator holds. own describes
// the state this start brings with it, when it does not come from the data directory.
func (n *Node) buildConsensus(own ...consensus.Option) error {
	n.dag = consensus.New(
		n.storage,
		n.cfg.Network.Validators(),
		n.network,
		n.systemPod,
		0, // epoch
		n.cfg.PrivateKey,
		n.state,
		append(n.consensusOptions(), own...)...,
	)
	if err := n.dag.LoadError(); err != nil {
		return fmt.Errorf("load consensus state:\n%w", err)
	}
	go n.processCommitted()

	// Without missing-ancestor recovery, a decided anchor whose ancestry never
	// gossips stalls the node.
	n.dag.SetVertexFetcher(n.newVertexFetcher())

	n.setupValidatorCallback()
	n.initAggregation()

	return nil
}

// deriveOwner returns the 32-byte owner pubkey from an Ed25519 private key.
func deriveOwner(priv ed25519.PrivateKey) [32]byte {
	var owner [32]byte
	copy(owner[:], priv.Public().(ed25519.PublicKey))

	return owner
}
