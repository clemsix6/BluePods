package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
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
	start       startMode // start is how the node gets its state, decided from its data directory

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
	isHolder   func(objectID [32]byte, replication uint16) bool // isHolder reports whether this node currently holds a replicated object

	// scans tracks the scan each epoch change starts and the fetches that follow it.
	// They outlive the commit that starts them and use the state, so Close waits for
	// them before closing storage.
	scans gosync.WaitGroup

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
	if cfg.Network == nil {
		return nil, errors.New("no network file: --network names the founders and the state every node starts from")
	}

	n := &Node{cfg: cfg, stats: newStats(), txIndex: newTxStatusIndex()}
	n.useTUI = !cfg.LogMode && cfg.LogFormat != "json" && term.IsTerminal(int(os.Stdout.Fd()))

	if err := n.open(); err != nil {
		n.Close()
		return nil, err
	}

	return n, nil
}

// open opens the node's components, in an order that makes it refuse what it must
// before it leaves a trace: the checks that need no storage come before the data
// directory is created, and the one of its content before the state is read and before
// a socket is opened.
func (n *Node) open() error {
	if err := n.checkFounderKey(); err != nil {
		return err
	}

	if err := n.initPodVM(); err != nil {
		return err
	}

	if err := n.initStorage(); err != nil {
		return err
	}

	var err error
	if n.start, err = n.decideStart(); err != nil {
		return err
	}

	if err := n.initState(); err != nil {
		return err
	}

	if err := n.initNetwork(); err != nil {
		return err
	}

	// Only a resume finds in the data directory what its engine is built on. A sync
	// replaces the storage first, and a founder has its genesis to write.
	if n.start == startResume {
		return n.resumeConsensus()
	}

	return nil
}

// Run starts the node and blocks until shutdown signal.
func (n *Node) Run() error {
	if err := n.goLive(); err != nil {
		return err
	}

	return n.serve()
}

// goLive takes the node to the point where it follows the network and answers requests,
// by the way decided when it was created.
func (n *Node) goLive() error {
	switch n.start {
	case startResume:
		return n.runResume()
	case startSync:
		return n.runJoin()
	default:
		return n.runFound()
	}
}

// enterMesh opens to the network a node whose engine is built: it answers, connects to
// the validators its state names, and serves snapshots. It registers nothing.
func (n *Node) enterMesh() error {
	n.setupMessageHandlers()
	n.setupRequestHandlers()

	if err := n.network.Start(); err != nil {
		return fmt.Errorf("start network:\n%w", err)
	}

	n.connectToExistingValidators()
	n.startSnapshots()

	return nil
}

// startSnapshots begins cutting the snapshots this node serves to those that join.
func (n *Node) startSnapshots() {
	n.snapManager = sync.NewSnapshotManager(n.storage, n.dag)
	n.snapManager.SetDomainExporter(n.state)
	n.snapManager.Start()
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

	// The DAG starts no scan once closed, and a closed network ends their fetches.
	n.scans.Wait()

	if n.podPool != nil {
		n.podPool.Close()
	}

	if n.storage != nil {
		n.storage.Close()
	}

	return nil
}
