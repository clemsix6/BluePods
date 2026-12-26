package main

import (
	"BluePods/internal/aggregation"
	"BluePods/internal/attest"
	"BluePods/internal/consensus"
	"BluePods/internal/logger"
	"BluePods/internal/types"
)

// initAggregation initializes the aggregation subsystem.
func (n *Node) initAggregation(validators *consensus.ValidatorSet) {
	blsKey, err := aggregation.DeriveFromED25519(n.cfg.PrivateKey)
	if err != nil {
		logger.Warn("failed to derive BLS key, attestation handler disabled", "error", err)
		return
	}

	n.blsKey = blsKey

	// Initialize epoch holders and set epoch transition callback
	if n.dag != nil {
		n.dag.InitEpochHolders()

		n.dag.OnEpochTransition(func(epoch uint64) {
			logger.Info("holders changed for epoch",
				"epoch", epoch,
				"holders", n.dag.EpochHoldersCount(),
			)

			// Background scan for object redistribution
			go n.scanObjectsForEpoch()
		})
	}

	// Set up isHolder closure for execution and storage sharding
	myPubkey := n.myPubkey()
	isHolder := n.buildIsHolder(myPubkey)

	n.isHolder = isHolder
	n.dag.SetIsHolder(isHolder)
	n.state.SetIsHolder(isHolder)

	// Attestation handler serves stored signatures and may sign on a bounded miss
	// for objects it holds at their current version.
	n.attHandler = aggregation.NewHandler(n.state, n.blsKey, n.storage, isHolder)

	// Wire object creation callback to tracker, threading the created object's
	// declared parent through to the tracker's child-count bookkeeping.
	n.state.SetOnObjectCreated(func(id [32]byte, version uint64, replication uint16, fees uint64, parentKind byte, parent [32]byte) {
		n.dag.TrackObject(id, version, replication, fees, parentKind, parent)
	})

	// Reverse direction: when a declared deletion settles in the commit loop,
	// the holder drops the object's stored body (a node that never held it
	// no-ops on a missing key).
	n.dag.SetOnObjectDeleted(func(id [32]byte) {
		n.state.DeleteObject(id)
	})

	// Same reverse direction for a declared reparent: the holder rewrites its
	// stored body's owner bytes, parent kind, and version to the new parent and
	// the tracker's already-bumped version, so every body-reading site
	// (GetObject, pod execution, the daemon's attestation collection) sees the
	// new owner and current version (a node that never held it no-ops on a
	// missing key).
	n.dag.SetOnObjectReparented(func(id [32]byte, newKind byte, newParent [32]byte, version uint64) {
		n.state.ReparentObject(id, newKind, newParent, version)
	})

	// Domain resolution measures a lease against the epoch the commit path
	// maintains: every node applying a given round reads the same value, so a
	// name expires at the same round everywhere. The reverse direction — the
	// registry consensus reads and writes — is wired at construction instead
	// (committedStateOpts), because rounds decided before it lands would revert
	// domain operations every other node applies.
	n.state.SetEpochSource(n.dag.LiveEpoch)

	// Creation-permission walk: the state layer asks consensus whether the tx
	// sender controls a created object's declared object-parent, resolved through
	// the global cascade walk over tracker metadata.
	n.state.SetParentValidator(func(kind byte, parent [32]byte, sender [32]byte, _ *types.Transaction) bool {
		return n.dag.ControlsParent(kind, parent, sender)
	})

	// Eager signing: at execution, a holder signs the persisted version and
	// stores it durably next to the object so attestation requests are pure reads.
	n.state.SetObjectSigner(func(id [32]byte, obj *types.Object) {
		hash := attest.ComputeObjectHash(obj)
		sig := n.blsKey.Sign(hash[:])

		if err := aggregation.PutObjectSig(n.storage, id, obj.Version(), sig); err != nil {
			logger.Warn("store object signature failed", "id_prefix", id[:4], "error", err)
		}
	})

	// Set up ATX proof verifier. The verifier selects the holder snapshot from
	// the attestation epoch carried on the ATX, validated against the commit
	// round's deterministic epoch (same epoch, or previous within grace).
	atxVerifier := aggregation.NewATXVerifier(aggregation.EpochResolver{
		HoldersForEpoch:     n.dag.HoldersForEpoch,
		CommitEpochForRound: n.dag.CommitEpochForRound,
		EpochLength:         n.dag.EpochLength(),
		GraceRounds:         consensus.EpochGraceRounds,
	})

	// Batch verifier: the round commit loop verifies a round's proofs across
	// cores in one parallel pass. SetATXProofVerifier stays wired as the inline
	// fallback, so a single-ATX verdict is identical either way.
	n.dag.SetATXProofVerifier(atxVerifier.Verify)
	n.dag.SetATXProofBatchVerifier(atxVerifier.VerifyBatch)

	// Set up fee system
	n.initFeeSystem(validators)

	logger.Info("aggregation initialized")
}

// initFeeSystem configures protocol-level fee deduction and storage deposits.
// The parameters themselves are already wired into consensus at construction
// (committedStateOpts): what this adds is the coin store and the holder
// computation, which only exist once the DAG does. Both sides read the
// SAME parameters — a second allocation here would let the deposit stamped on a
// created object and the fee debited for it drift under any future change.
func (n *Node) initFeeSystem(validators *consensus.ValidatorSet) {
	feeParams := n.feeParams()

	// Wire into DAG for fee deduction at commit
	n.dag.SetFeeSystem(n.state, feeParams, n.holdersOf)

	// Wire into state for storage deposits on object creation/deletion
	n.state.SetStorageFees(
		feeParams.StorageFee,
		feeParams.IndexEntryFee,
		feeParams.StorageRefundBPS,
		validators.Len(),
	)

	// Wire into state for the instructions a declared gas budget buys
	n.state.SetInstructionsPerGas(feeParams.InstructionsPerGas)

	// Bind the storage-deposit formula to the SAME live validator set consensus
	// reads, so the deposit stamped on a created object always equals the storage
	// fee debited at commit, across both validator-set growth and shrinkage.
	n.state.SetValidatorCount(validators.Len)
}

// holdersOf returns the validators that hold an object. Fees depend on it, so it
// reads the set frozen for the epoch, the one every node shares: the live set
// already counts whoever registered since, and a node that restarted or joined in
// between would charge other amounts than the rest of the network.
func (n *Node) holdersOf(objectID [32]byte, replication int) []consensus.Hash {
	return aggregation.NewRendezvous(n.dag.EpochHolders()).ComputeHolders(objectID, replication)
}

// buildIsHolder creates a closure that checks if this node is a holder for an object.
func (n *Node) buildIsHolder(myPubkey consensus.Hash) func(objectID [32]byte, replication uint16) bool {
	return func(objectID [32]byte, replication uint16) bool {
		// Singletons: all validators hold them
		if replication == 0 {
			return true
		}

		holders := n.holdersOf(objectID, int(replication))
		for _, h := range holders {
			if h == myPubkey {
				return true
			}
		}

		return false
	}
}

// scanObjectsForEpoch performs a background scan after epoch transitions.
// Identifies objects that need to be fetched or can be dropped.
func (n *Node) scanObjectsForEpoch() {
	myPubkey := n.myPubkey()
	isHolder := n.buildIsHolder(myPubkey)

	hasLocal := func(id [32]byte) bool {
		return n.state.GetObject(id) != nil
	}

	result := n.dag.ScanObjects(isHolder, hasLocal)

	// Fetch objects we should hold but don't have, over the QUIC mesh.
	for _, id := range result.NeedFetch {
		go func(objectID [32]byte) {
			data := n.fetchObjectFromHolder(objectID)
			if data == nil {
				logger.Debug("epoch scan: fetch failed", "id_prefix", objectID[:4])
				return
			}

			n.state.SetObject(data)
		}(id)
	}

	// Objects to drop are handled lazily (not deleted immediately)
}
