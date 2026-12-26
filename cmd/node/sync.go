package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/state"
	"BluePods/internal/sync"
	"BluePods/internal/types"
)

// snapshotResult holds the result of applying a snapshot.
type snapshotResult struct {
	lastCommittedRound uint64                         // lastCommittedRound is the round of the last committed vertex
	validators         []*consensus.ValidatorInfo     // validators is the set of validators from the snapshot
	vertices           []consensus.VertexEntry        // vertices is the set of vertices from the snapshot
	trackerEntries     []consensus.ObjectTrackerEntry // trackerEntries is the set of object tracker entries
	domainEntries      []state.DomainEntry            // domainEntries is the set of domain mappings from the snapshot
	issuanceRateMicro  uint64                         // issuanceRateMicro is the restored thermostat rate, applied via a DAG construction Option
	regimeState        []byte                         // regimeState is the consensus epoch/latch state, applied via WithSyncedRegimeState so a joiner past the first boundary resolves epochs
}

// runValidator runs the node as a new validator: sync then participate.
func (n *Node) runValidator() error {
	// Create buffer to collect vertices during sync
	n.syncBuffer.Store(sync.NewVertexBuffer())

	// Set up handler to buffer vertices. A gossiped transaction (tagged) is not a
	// vertex and must not enter the buffer, where replay would misparse it; the
	// joining node is not yet producing, and producers re-gossip pending txs, so
	// dropping it here is safe.
	n.network.OnMessage(func(peer *network.Peer, data []byte) {
		if _, ok := network.DecodeGossipTx(data); ok {
			return
		}

		logger.Debug("buffering vertex", "from", peer.Address(), "len", len(data))
		if buf := n.syncBuffer.Load(); buf != nil {
			buf.Add(data)
		}
	})

	// Connect to bootstrap
	peer, err := n.network.Connect(n.cfg.BootstrapAddr)
	if err != nil {
		return fmt.Errorf("connect to bootstrap:\n%w", err)
	}

	logger.Info("connected to bootstrap", "addr", peer.Address())

	// Perform full sync (as validator, not listener)
	// Note: performSync sets up message handlers before returning
	if err := n.performSync(peer, true); err != nil {
		return fmt.Errorf("sync failed:\n%w", err)
	}

	// Set up request handlers for snapshot serving and attestations
	n.setupRequestHandlers()

	// Start network listener early so other validators can connect to us.
	// With the shared transport, the listener uses the same UDP socket as outgoing connections.
	if err := n.network.Start(); err != nil {
		return fmt.Errorf("start network:\n%w", err)
	}

	// Connect to existing validators from snapshot to form mesh network
	n.connectToExistingValidators()

	// Start processing committed transactions
	go n.processCommitted()

	// Register as validator by sending raw tx to bootstrap
	if err := n.registerAsValidator(); err != nil {
		return fmt.Errorf("register validator:\n%w", err)
	}

	// Start snapshot manager
	n.snapManager = sync.NewSnapshotManager(n.storage, n.dag)
	n.snapManager.SetDomainExporter(n.state)
	n.snapManager.Start()

	logger.Info("validator mode active", "round", n.dag.Round())
	events.NodeReady(n.dag.Round())

	return n.serve()
}

// runListener runs the node in listener mode (observe only).
func (n *Node) runListener() error {
	// Create buffer to collect vertices during sync
	n.syncBuffer.Store(sync.NewVertexBuffer())

	// Set up handler to buffer vertices. Skip gossiped transactions (tagged): they
	// are not vertices and a listener never produces, so they are dropped here.
	n.network.OnMessage(func(peer *network.Peer, data []byte) {
		if _, ok := network.DecodeGossipTx(data); ok {
			return
		}

		if buf := n.syncBuffer.Load(); buf != nil {
			buf.Add(data)
		}
	})

	// Connect to bootstrap
	peer, err := n.network.Connect(n.cfg.BootstrapAddr)
	if err != nil {
		return fmt.Errorf("connect to bootstrap:\n%w", err)
	}

	logger.Info("connected to bootstrap", "addr", peer.Address())

	// Perform full sync (listener mode)
	// Note: performSync sets up message handlers before returning
	if err := n.performSync(peer, false); err != nil {
		return fmt.Errorf("sync failed:\n%w", err)
	}

	// Process committed transactions
	go n.processCommitted()

	return n.serve()
}

// performSync executes the full sync process: buffer, snapshot, replay.
// If asValidator is true, initializes for active participation instead of listener mode.
func (n *Node) performSync(peer *network.Peer, asValidator bool) error {
	// Wait to buffer enough vertices (covers snapshot interval)
	bufferDuration := time.Duration(n.cfg.SyncBufferSec) * time.Second
	logger.Info("buffering vertices", "duration", bufferDuration)
	time.Sleep(bufferDuration)

	logger.Info("buffer status",
		"vertices", n.syncBuffer.Load().Len(),
		"minRound", n.syncBuffer.Load().MinRound(),
		"maxRound", n.syncBuffer.Load().MaxRound(),
	)

	// Request and apply snapshot
	result, err := n.requestAndApplySnapshot(peer)
	if err != nil {
		return fmt.Errorf("apply snapshot:\n%w", err)
	}

	// Initialize full node components
	if err := n.initPodVM(); err != nil {
		return fmt.Errorf("init podvm:\n%w", err)
	}

	if err := n.initState(); err != nil {
		return fmt.Errorf("init state:\n%w", err)
	}

	// Initialize consensus with appropriate mode
	if asValidator {
		if err := n.initConsensusForValidator(result); err != nil {
			return fmt.Errorf("init consensus:\n%w", err)
		}
	} else {
		if err := n.initConsensusForListener(result); err != nil {
			return fmt.Errorf("init consensus:\n%w", err)
		}
	}

	// The committed frontier the rebuilt state describes, read BEFORE replay
	// moves it: it is the floor the anchor quorum must attest at or above, so
	// the proof covers the state that came off the wire and not merely some
	// later frontier this node reached on its own.
	if n.idxManager == nil {
		return fmt.Errorf("no index rebuilt from the snapshot: nothing to verify the join against")
	}

	rebuiltFrontier, _ := n.idxManager.CommittedFrontier()

	// Switch message handler BEFORE replay to avoid losing vertices.
	// New vertices go directly to the DAG while we replay the buffer; gossiped
	// transactions enter the pending set (handleGossipMessage tells them apart).
	n.network.OnMessage(func(peer *network.Peer, data []byte) {
		logger.Debug("gossip received", "from", peer.Address(), "len", len(data))
		n.handleGossipMessage(peer, data)
	})

	// Replay buffered vertices through DAG
	if err := n.replayBufferedVertices(result.lastCommittedRound); err != nil {
		return fmt.Errorf("replay vertices:\n%w", err)
	}

	// Purge pending vertices whose parents predate the snapshot
	minRound := snapshotMinRound(result.vertices)
	if minRound > 0 {
		n.dag.PurgePendingBeforeRound(minRound)
	}

	// Clear buffer
	if buf := n.syncBuffer.Swap(nil); buf != nil {
		buf.Clear()
	}

	// Fail-closed: everything above is the source's claim until a stake quorum
	// of the checkpointed validator set attests the root this node rebuilt for
	// itself (see checkpoint.go for the chain). A node that cannot prove its
	// state never reaches sync.completed, so nothing downstream — the
	// harness's readiness gate included — ever observes it as live.
	if err := n.verifySyncedState(rebuiltFrontier); err != nil {
		return fmt.Errorf("verify synced state:\n%w", err)
	}

	// Proven, and only now the node's own: a later restart resumes from this
	// directory instead of asking a peer for the state again (see resume.go).
	// The mark is written strictly after the gate, so the directory a REFUSED
	// join leaves behind — the source's snapshot, already applied here — stays
	// foreign and faces the gate again on the next start.
	if err := consensus.MarkStateAdopted(n.storage); err != nil {
		return fmt.Errorf("mark state adopted:\n%w", err)
	}

	logger.Info("sync complete", "round", n.dag.Round())
	events.SyncCompleted(n.dag.Round())

	return nil
}

// requestAndApplySnapshot requests a snapshot from a peer and applies it locally.
func (n *Node) requestAndApplySnapshot(peer *network.Peer) (*snapshotResult, error) {
	logger.Info("requesting snapshot")

	data, err := sync.RequestSnapshot(peer)
	if err != nil {
		return nil, fmt.Errorf("request snapshot:\n%w", err)
	}

	snapshot, err := sync.ApplySnapshot(n.storage, data)
	if err != nil {
		return nil, fmt.Errorf("apply snapshot:\n%w", err)
	}

	result := &snapshotResult{
		lastCommittedRound: snapshot.LastCommittedRound(),
		validators:         sync.ExtractValidators(snapshot),
		vertices:           sync.ExtractVertices(snapshot),
		trackerEntries:     sync.ExtractTrackerEntries(snapshot),
		domainEntries:      sync.ExtractDomains(snapshot),
		issuanceRateMicro:  snapshot.IssuanceRateMicro(),
		regimeState:        sync.ExtractRegimeState(snapshot),
	}

	// Import domain entries into state
	if len(result.domainEntries) > 0 {
		n.state.ImportDomains(result.domainEntries)
	}

	// Restore the protocol supply and coins_total counters. ApplySnapshot(db) has
	// no *state.State, so the restore lives here where the state handle is
	// available.
	n.state.SetTotalSupply(snapshot.TotalSupply())
	n.state.SetCoinsTotal(snapshot.CoinsTotal())

	logger.Info("snapshot applied",
		"round", result.lastCommittedRound,
		"objects", snapshot.ObjectsLength(),
		"validators", len(result.validators),
		"vertices", len(result.vertices),
		"trackerEntries", len(result.trackerEntries),
		"domains", len(result.domainEntries),
	)

	var checksum [32]byte
	copy(checksum[:], snapshot.ChecksumBytes())
	events.SnapshotApplied(result.lastCommittedRound, checksum, snapshot.ObjectsLength())

	return result, nil
}

// initConsensusForListener initializes the DAG in listener mode (observe only).
func (n *Node) initConsensusForListener(result *snapshotResult) error {
	validators := n.buildValidatorSetFromSnapshot(result.validators)

	opts := []consensus.Option{
		consensus.WithLastCommittedRound(result.lastCommittedRound),
		consensus.WithListenerMode(),
		consensus.WithImportData(result.vertices, result.trackerEntries),
		consensus.WithIssuanceRate(result.issuanceRateMicro),
		consensus.WithSyncedRegimeState(result.regimeState),
	}

	if n.cfg.EpochLength > 0 {
		opts = append(opts, consensus.WithEpochLength(n.cfg.EpochLength))
	}

	// The index rebuilt from the applied snapshot, the domain registry and the
	// governed fee parameters — installed before New starts a goroutine. See
	// committedStateOpts for the rebuild and the frontier seed's derivation.
	opts = append(opts, n.committedStateOpts()...)

	n.dag = consensus.New(
		n.storage,
		validators,
		nil, // no broadcaster for listener
		n.systemPod,
		0, // epoch
		n.cfg.PrivateKey,
		n.state,
		opts...,
	)

	// Wire missing-ancestor recovery (synced-listener construction site). A listener
	// commits the ordered log too, so it needs active recovery for liveness.
	n.dag.SetVertexFetcher(n.newVertexFetcher())

	n.setupValidatorCallback()

	// The same aggregation wiring the validator path gets. A listener produces
	// nothing, but it COMMITS the same ordered log: it applies the same declared
	// operations, stamps the same storage deposits, and anchors the same index
	// root in the snapshots it serves. A listener built without this reverts
	// every domain operation validators apply (no epoch source for lease
	// resolution) and stamps zero-fee deposits — a permanent divergence from the
	// state every validator holds. The path is unreachable-broken upstream today
	// (requestAndApplySnapshot dereferences a nil n.state in listener mode, which
	// is out of this task's scope), so the point of wiring it symmetrically is
	// that fixing that panic cannot silently resurrect a divergent node class.
	n.initAggregation(validators)
	n.dag.Start()

	return nil
}

// initConsensusForValidator initializes the DAG for active participation.
func (n *Node) initConsensusForValidator(result *snapshotResult) error {
	logger.Info("snapshot validators received", "count", len(result.validators))
	validators := n.buildValidatorSetFromSnapshot(result.validators)
	logger.Info("validator set created", "size", validators.Len())

	opts := []consensus.Option{
		consensus.WithLastCommittedRound(result.lastCommittedRound),
		consensus.WithMinValidators(n.cfg.MinValidators),
		consensus.WithImportData(result.vertices, result.trackerEntries),
		consensus.WithIssuanceRate(result.issuanceRateMicro),
		consensus.WithSyncedRegimeState(result.regimeState),
	}

	if n.cfg.GossipFanout > 0 {
		opts = append(opts, consensus.WithGossipFanout(n.cfg.GossipFanout))
	}

	opts = n.appendEpochOpts(opts)

	// The index rebuilt from the applied snapshot, the domain registry and the
	// governed fee parameters. A synced validator produces vertices as soon as
	// it is registered, so an index wired any later is not a silent gap: it
	// anchors (0, zero root) in every vertex, and stage-1 ingress verification
	// makes every indexed peer reject them once the vertex round leaves the
	// genesis epoch. See committedStateOpts for the frontier seed's derivation.
	opts = append(opts, n.committedStateOpts()...)

	n.dag = consensus.New(
		n.storage,
		validators,
		n.network, // broadcaster for active participation
		n.systemPod,
		0, // epoch
		n.cfg.PrivateKey,
		n.state,
		opts...,
	)

	// Wire missing-ancestor recovery (synced-validator construction site).
	n.dag.SetVertexFetcher(n.newVertexFetcher())

	logger.Info("DAG created for validator mode",
		"validators", n.dag.ValidatorsInfo(),
		"round", n.dag.Round(),
		"minValidators", n.cfg.MinValidators,
	)

	n.setupValidatorCallback()
	n.initAggregation(validators)
	n.dag.Start()

	return nil
}

// buildValidatorSetFromSnapshot creates a ValidatorSet from snapshot validators.
// It preserves both pubkeys and network addresses from the snapshot.
func (n *Node) buildValidatorSetFromSnapshot(validators []*consensus.ValidatorInfo) *consensus.ValidatorSet {
	// Create empty validator set
	vs := consensus.NewValidatorSet(nil)

	logger.Info("building validator set from snapshot",
		"count", len(validators),
	)

	// Add each validator with their full info: pubkey, QUIC address, BLS key AND
	// stake. The stake must be carried, not dropped: the genesis holder snapshot is
	// refrozen from this live set whenever a registration commits during the genesis
	// epoch (freezeGenesisHolders reads d.validators), so a stake-less founder here
	// would refreeze a zero-stake committee — its capped stake total collapses to zero
	// and the joiner can never reach the production or strict-commit quorum, wedging
	// the relaxed bootstrap on a committed member that can never produce.
	//
	// RewardCoin must also be carried explicitly: AddWithStake doubles as the
	// epoch-holder-snapshot constructor, which intentionally omits RewardCoin (see
	// epoch_persist.go), so dropping it here would zero the founder's reward-coin
	// designation on every syncing node forever — the founder never re-registers to
	// repair it the way a non-founder does, so any epoch credit targeting it lands
	// on the bootstrap node but is silently skipped everywhere else, forking the
	// state fingerprint.
	for _, v := range validators {
		vs.AddWithStake(v.Pubkey, v.QUICAddr, v.BLSPubkey, v.SelfStake, v.DelegatedTotal, v.Jailed)
		vs.SetRewardCoin(v.Pubkey, v.RewardCoin)
		logger.Debug("added validator from snapshot",
			"pubkey", hex.EncodeToString(v.Pubkey[:8]),
			"quic", v.QUICAddr,
			"selfStake", v.SelfStake,
		)
	}

	return vs
}

// connectToExistingValidators connects to all validators from the snapshot.
// This is called after sync to form the mesh network with existing validators.
func (n *Node) connectToExistingValidators() {
	myPubkey := n.cfg.PrivateKey.Public().(ed25519.PublicKey)
	validators := n.dag.ValidatorsInfo()

	for _, info := range validators {
		// Skip self
		if bytes.Equal(info.Pubkey[:], myPubkey) {
			continue
		}

		// Skip validators without QUIC address
		if info.QUICAddr == "" {
			continue
		}

		go n.connectToValidator(info)
	}
}

// replayBufferedVertices injects buffered vertices into the DAG.
func (n *Node) replayBufferedVertices(lastCommittedRound uint64) error {
	// Replay ALL buffered vertices, not just those after lastCommittedRound.
	// The snapshot may not include all historical vertices, and the buffer
	// contains vertices received during sync that complete the chain.
	// The DAG will handle duplicates and out-of-order vertices gracefully.
	vertices := n.syncBuffer.Load().GetAll()

	// Count unique producers in buffer to debug sync issues
	producers := make(map[string]int)
	for _, data := range vertices {
		v := types.GetRootAsVertex(data, 0)
		prod := hex.EncodeToString(v.ProducerBytes()[:8])
		producers[prod]++
	}

	logger.Info("replaying vertices",
		"count", len(vertices),
		"fromSnapshot", lastCommittedRound,
		"bufferMinRound", n.syncBuffer.Load().MinRound(),
		"bufferMaxRound", n.syncBuffer.Load().MaxRound(),
		"dagRoundAfterImport", n.dag.Round(),
		"producersInBuffer", producers,
	)

	// AddVertex's bool is the relay gate, not a storage report (see its doc
	// comment): a quarantined replay is stored but returns false. Count what is
	// actually being counted here so this log does not silently under-report
	// progress relative to what landed in the store.
	relayed := 0
	for _, data := range vertices {
		if n.dag.AddVertex(data) {
			relayed++
		}
	}

	logger.Info("replay complete",
		"relayed", relayed,
		"total", len(vertices),
		"dagRoundNow", n.dag.Round(),
	)

	return nil
}

// snapshotMinRound returns the minimum round from snapshot vertices.
// Returns 0 if no vertices are present.
func snapshotMinRound(vertices []consensus.VertexEntry) uint64 {
	if len(vertices) == 0 {
		return 0
	}

	minRound := vertices[0].Round
	for _, v := range vertices[1:] {
		if v.Round < minRound {
			minRound = v.Round
		}
	}

	return minRound
}
