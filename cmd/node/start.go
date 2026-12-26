package main

import (
	"errors"
	"fmt"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/genesis"
	"BluePods/internal/logger"
)

// startMode is the way a node gets the state it starts with.
type startMode int

const (
	// startResume boots from the state the data directory holds as the node's own.
	startResume startMode = iota

	// startSync takes the state from the upstream, and proves it before going live.
	startSync

	// startFound writes the state the network file describes.
	startFound
)

var (
	// errUnadoptedState refuses a directory whose state the node never adopted, and
	// no upstream to replace it from. Neither resuming it nor writing a genesis over
	// it would do: both would make what a refused join left there the node's own.
	errUnadoptedState = errors.New("the data directory holds state this node never adopted, left by a join that was refused or interrupted: pass --bootstrap-addr to sync again")

	// errNothingToStartFrom refuses an empty directory to a node that can neither sync
	// nor write a genesis.
	errNothingToStartFrom = errors.New("the data directory is empty and this node's key is not one of the network's founders: pass --bootstrap-addr to sync from a node of the network, or --key with a founder's key")
)

// decideStart says how the node starts, from what its data directory holds, the
// upstream it was given and the founders of the network file. A listener follows the
// same rules as any node. It reads the storage and changes nothing.
//
// The network is compared first: whatever the upstream, a directory that belongs to
// another network is neither resumed nor replaced.
func (n *Node) decideStart() (startMode, error) {
	id, adopted := consensus.AdoptedNetwork(n.storage)

	switch {
	case adopted && id != n.cfg.Network.ID():
		return 0, fmt.Errorf("the data directory %s belongs to network %x and the network file describes %x: pass --network with the file of that network, or --data with another directory",
			n.cfg.DataPath, id, n.cfg.Network.ID())
	case adopted:
		return startResume, nil
	case n.cfg.BootstrapAddr != "":
		return startSync, nil
	case !n.storage.Empty():
		return 0, errUnadoptedState
	case n.cfg.founder() == nil:
		return 0, errNothingToStartFrom
	}

	return startFound, nil
}

// checkFounderKey refuses to start a founder whose entry lists another BLS key than the
// one this node derives and signs with: no node of the network could verify a single
// attestation it gives.
func (n *Node) checkFounderKey() error {
	founder := n.cfg.founder()
	if founder == nil {
		return nil
	}

	key, err := aggregation.DeriveFromED25519(n.cfg.PrivateKey)
	if err != nil {
		return fmt.Errorf("derive BLS key:\n%w", err)
	}

	if own := key.PublicKeyBytes(); founder.BLSKey != genesis.Hex48(own) {
		return fmt.Errorf("the network file lists BLS key %x for this node's key, which derives %x: the entry was not made from this key, build it again with bpctl network founder",
			founder.BLSKey, own)
	}

	return nil
}

// runFound starts a founder that holds nothing from the network file. It registers
// nothing: the file already made it a validator.
//
// The other founders are asked before the engine exists, so until they have answered
// there is nothing to sign with, nothing to accept into and nothing to write: whatever
// stops the node before then leaves the directory empty.
func (n *Node) runFound() error {
	n.answerHoldingNothing()

	if err := n.network.Start(); err != nil {
		return fmt.Errorf("start network:\n%w", err)
	}

	if err := n.askOtherFounders(foundingLimits); err != nil {
		return fmt.Errorf("start from the network file:\n%w", err)
	}

	if err := n.foundConsensus(); err != nil {
		return err
	}
	n.setupMessageHandlers()
	n.setupRequestHandlers()
	n.connectToExistingValidators()
	n.startSnapshots()

	logger.Info("started from the network file", "network", n.cfg.Network.Name, "founders", len(n.cfg.Network.Founders))
	events.NodeReady(n.dag.LastCommittedRound())

	return nil
}
