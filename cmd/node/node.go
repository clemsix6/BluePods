package main

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"os/signal"
	gosync "sync"
	"sync/atomic"
	"syscall"

	"golang.org/x/term"

	"BluePods/cmd/node/tui"
	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/index"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/podvm"
	"BluePods/internal/state"
	"BluePods/internal/storage"
	"BluePods/internal/sync"
)

// Node represents a running BluePods node.
type Node struct {
	cfg         *Config
	storage     *storage.Storage
	podPool     *podvm.Pool
	state       *state.State
	network     *network.Node
	dag         *consensus.DAG
	idxManager  *index.Manager
	snapManager *sync.SnapshotManager
	syncBuffer  atomic.Pointer[sync.VertexBuffer] // syncBuffer holds vertices during sync
	systemPod   [32]byte

	// Observability sources, fed from the committed stream and submission ingress.
	stats   *Stats         // stats accumulates transaction-derived counters
	txIndex *txStatusIndex // txIndex maps a tx hash to its last-known status

	useTUI bool // useTUI is true when the dashboard should run instead of line logs

	// fees holds the governed fee parameters, allocated once by feeParams() and
	// shared by consensus (lease pricing, the lease cap, the grace window) and
	// state (storage deposits), which must read identical values.
	fees *consensus.FeeParams

	// Aggregation components
	blsKey     *aggregation.BLSKeyPair                          // blsKey is the BLS key for signing attestations
	attHandler *aggregation.Handler                             // attHandler responds to attestation requests
	rendezvous *aggregation.Rendezvous                          // rendezvous computes object-holder mappings
	isHolder   func(objectID [32]byte, replication uint16) bool // isHolder reports whether this node currently holds a replicated object

	// Search for the objects an epoch hands to this node. It outlives the commit that
	// starts it, and reads the state, so Close ends it before closing storage.
	scans    gosync.WaitGroup   // scans tracks the searches still running
	endScans context.CancelFunc // endScans stops them; nil when none ever started

	// Faucet serialization. Every faucet split mutates the single genesis reserve
	// coin, so concurrent requests would all read the same version and lose the
	// version race at commit. faucetMu serializes request handling and
	// faucetNextVersion tracks the reserve coin's next version across in-flight
	// splits so sequential requests carry V, V+1, V+2 in submission order.
	faucetMu          gosync.Mutex // faucetMu serializes faucet request handling
	faucetNextVersion uint64       // faucetNextVersion is the reserve coin version the next split will reference

	// anchorCache holds the most recently assembled GetIndexAnchor quorum
	// bundle, reassembled only when this node's own committed frontier advances.
	anchorCache indexAnchorCache
}

// NewNode creates and initializes a new node.
func NewNode(cfg *Config) (*Node, error) {
	n := &Node{cfg: cfg, stats: newStats(), txIndex: newTxStatusIndex()}
	n.useTUI = !cfg.LogMode && cfg.LogFormat != "json" && term.IsTerminal(int(os.Stdout.Fd()))

	// Listener mode needs storage for snapshot and network
	if cfg.Listener {
		if cfg.BootstrapAddr == "" {
			return nil, fmt.Errorf("listener mode requires --bootstrap-addr")
		}

		if err := n.initStorage(); err != nil {
			return nil, err
		}

		if err := n.initNetwork(); err != nil {
			n.Close()
			return nil, err
		}

		return n, nil
	}

	// Full node initialization
	if err := n.initStorage(); err != nil {
		return nil, err
	}

	if err := n.initPodVM(); err != nil {
		n.Close()
		return nil, err
	}

	if err := n.initState(); err != nil {
		n.Close()
		return nil, err
	}

	if err := n.initNetwork(); err != nil {
		n.Close()
		return nil, err
	}

	// Skip DAG creation for validators that will sync: they create theirs after
	// receiving the snapshot. A node restarting over state it already owns is
	// not one of them, however much its flags look alike — it builds its DAG
	// here, from the data directory, and syncs nothing (see resume.go).
	if cfg.BootstrapAddr == "" || n.resumesFromLocalState() {
		if err := n.initConsensus(); err != nil {
			n.Close()
			return nil, err
		}
	}

	return n, nil
}

// Run starts the node and blocks until shutdown signal.
func (n *Node) Run() error {
	// Listener mode: sync then observe
	if n.cfg.Listener {
		return n.runListener()
	}

	// Restart over the node's own committed state: boot from it and rejoin.
	if n.resumesFromLocalState() {
		return n.runResume()
	}

	// Validator mode: sync then participate (not bootstrap, has bootstrap-addr)
	if !n.cfg.Bootstrap && n.cfg.BootstrapAddr != "" {
		return n.runValidator()
	}

	// Bootstrap mode: start fresh
	return n.runBootstrap()
}

// runBootstrap starts the node in bootstrap mode. It is not exclusively the
// genesis path: it is also Run's general fallthrough, reached by any
// non-genesis node with no upstream — started with neither --bootstrap nor
// --bootstrap-addr — and no resumable local state (an operator/supervisor
// mistake — e.g. retrying a refused join without --bootstrap-addr — not a
// fresh genesis). Only a genuine genesis start (cfg.Bootstrap) originates the
// state in its data directory and owns it outright, so only that case marks
// the state adopted below; marking the fallthrough case too would launder a
// directory the join gate refused (residue: cursor and live validator set,
// no marker — see
// internal/consensus/adopted.go) into permanently-adopted state on the
// strength of one misconfigured start.
func (n *Node) runBootstrap() error {
	if n.cfg.Bootstrap {
		if err := consensus.MarkStateAdopted(n.storage); err != nil {
			return fmt.Errorf("mark state adopted:\n%w", err)
		}
	}

	if err := n.network.Start(); err != nil {
		return fmt.Errorf("start network:\n%w", err)
	}

	n.setupMessageHandlers()
	n.setupRequestHandlers()

	// Start snapshot manager for bootstrap nodes
	n.snapManager = sync.NewSnapshotManager(n.storage, n.dag)
	n.snapManager.SetDomainExporter(n.state)
	n.snapManager.Start()

	events.NodeReady(n.dag.LastCommittedRound())

	return n.serve()
}

// processCommitted handles committed transactions from the DAG, feeding the
// stats source and the tx-status index before logging. Every construction path
// starts it right after the DAG, and it takes no lock of the commit loop, which
// waits for it whenever the stream is full.
func (n *Node) processCommitted() {
	for tx := range n.dag.Committed() {
		n.stats.record(tx)
		n.txIndex.markCommitted(tx)
		n.txIndex.prune(tx.Round)

		hash := hex.EncodeToString(tx.Hash[:8])
		if tx.Success {
			logger.Info("committed tx", "hash", hash, "func", tx.Function)
		} else {
			logger.Warn("conflicted tx", "hash", hash, "reason", tx.Reason.String())
		}
	}
}

// waitForShutdown blocks until SIGINT or SIGTERM is received.
func (n *Node) waitForShutdown() error {
	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)

	sig := <-sigCh
	logger.Info("shutting down", "signal", sig.String())
	events.NodeStopping(sig.String())

	return n.Close()
}

// Snapshot assembles the dashboard view from the stats source plus live DAG and
// network reads. It implements tui.Provider.
func (n *Node) Snapshot() tui.Snapshot {
	s := tui.Snapshot{
		NodeAddr: n.cfg.QUICAddress,
		TotalTx:  n.stats.TotalTx(),
		FailedTx: n.stats.FailedTx(),
		TPS:      n.stats.TPS(),
	}

	if n.dag != nil {
		s.Round = n.dag.Round()
		s.Epoch = n.dag.Epoch()
		s.LastCommitted = n.dag.LastCommittedRound()
		s.Validators = len(n.dag.ValidatorsInfo())
	}

	if n.network != nil {
		s.ConnectedPeers = n.network.ConnectedPeers()
	}

	for _, tx := range n.stats.Recent() {
		s.Recent = append(s.Recent, tui.RecentTx{
			Hash:     hex.EncodeToString(tx.Hash[:4]),
			Function: tx.Function,
			Success:  tx.Success,
			Reason:   tx.Reason.String(),
		})
	}

	return s
}

// serve blocks until shutdown, running the dashboard on a terminal or waiting for
// a signal otherwise. Both paths end by closing the node.
func (n *Node) serve() error {
	if n.useTUI {
		if err := n.redirectLogsToDisk(); err != nil {
			logger.Warn("dashboard disabled, logging to terminal", "error", err)
			return n.waitForShutdown()
		}

		err := tui.Run(n)
		n.Close()
		return err
	}

	return n.waitForShutdown()
}

// redirectLogsToDisk sends log output to a file under the data directory so log
// lines do not corrupt the dashboard. The file is left open for the lifetime of
// the process; the OS closes it on exit.
func (n *Node) redirectLogsToDisk() error {
	path := n.cfg.DataPath + "/node.log"
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return fmt.Errorf("open log file %s:\n%w", path, err)
	}

	logger.SetOutput(f)
	return nil
}

// myPubkey returns this node's public key as a consensus.Hash.
func (n *Node) myPubkey() consensus.Hash {
	var pk consensus.Hash
	copy(pk[:], n.cfg.PrivateKey.Public().(ed25519.PublicKey))
	return pk
}

// Close shuts down all node components gracefully.
func (n *Node) Close() error {
	if n.snapManager != nil {
		n.snapManager.Stop()
	}

	if n.dag != nil {
		n.dag.Close()
	}

	if n.network != nil {
		n.network.Close()
	}

	n.stopObjectScans()

	if n.podPool != nil {
		n.podPool.Close()
	}

	if n.storage != nil {
		n.storage.Close()
	}

	return nil
}
