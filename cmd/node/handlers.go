package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"time"

	"BluePods/internal/aggregation"
	"BluePods/internal/consensus"
	"BluePods/internal/events"
	"BluePods/internal/logger"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// setupMessageHandlers configures network message handlers.
func (n *Node) setupMessageHandlers() {
	n.network.OnMessage(func(peer *network.Peer, data []byte) {
		n.handleGossipMessage(peer, data)
	})
}

// handleGossipMessage dispatches a message received on the one-way gossip stream.
// The stream carries two kinds of payload: a gossiped transaction (tagged with
// MsgGossipTx) and a vertex (an untagged FlatBuffer). A tagged transaction is
// added to the local pending set so a producer includes it in its next vertex,
// then re-gossiped; anything else is treated as a vertex. Without this split a
// forwarded transaction is parsed as a vertex, fails validation, and is dropped,
// which makes GossipTx a no-op and silently strands transactions submitted to a
// non-producing peer.
func (n *Node) handleGossipMessage(peer *network.Peer, data []byte) {
	if body, ok := network.DecodeGossipTx(data); ok {
		n.ingestGossipedTx(body, data)
		return
	}

	n.handleVertexMessage(peer, data)
}

// ingestGossipedTx adds a gossiped transaction to the pending set and forwards it.
// The original tagged bytes are re-gossiped so the transaction reaches producers
// that this peer does not connect to directly. The network layer's dedup filter
// stops the forward from looping.
//
// A gossiped body passed through no ingress of this node's, so it runs the same
// shape gate a submission does: queuing a shape this node would refuse from a
// client makes it the carrier that includes it in a vertex and hands it to the
// rest of the mesh. A refused body is neither queued nor forwarded. The
// rejection reason follows innerTx's classification, the same vocabulary the
// submission seam uses: "invalid_submission" for a structural failure,
// "malformed_shape" for a shape-gate refusal.
func (n *Node) ingestGossipedTx(body, tagged []byte) {
	if n.dag == nil {
		return
	}

	if _, reason, err := innerTx(body); err != nil {
		logger.Warn("gossiped tx refused", "error", err)
		events.IngressTxRejected(reason, err.Error())
		return
	}

	n.dag.SubmitTx(body)

	if n.network != nil {
		_ = n.network.Gossip(tagged, 10)
	}
}

// handleVertexMessage processes a vertex received over gossip and relays it on
// first sight so vertices propagate across the mesh even without full
// connectivity. AddVertex's verdict is the relay gate, not a storage report: a
// vertex whose anchored index root this node disproved is stored and served on
// request but comes back false here, so this node never amplifies it.
func (n *Node) handleVertexMessage(peer *network.Peer, data []byte) {
	v := types.GetRootAsVertex(data, 0)
	logger.Debug("received vertex",
		"round", v.Round(),
		"producer", hex.EncodeToString(v.ProducerBytes()[:8]),
		"from", peer.Address(),
	)

	if n.dag.AddVertex(data) {
		n.relayVertex(data)
	}
}

// relayVertex gossips a received vertex to other peers.
// This ensures vertices propagate through the mesh network even if
// nodes don't have direct connections to all validators.
func (n *Node) relayVertex(data []byte) {
	if n.network != nil {
		// Use smaller fanout for relay to avoid amplification
		_ = n.network.Gossip(data, 10)
	}
}

// GossipTx gossips a transaction (raw or ATX) to mesh peers so a producer that
// did not receive the submission directly still includes it in a vertex. The
// transaction is tagged (MsgGossipTx) so a receiving peer adds it to its pending
// set instead of misparsing the bytes as a vertex.
func (n *Node) GossipTx(tx []byte) {
	if n.network != nil {
		n.network.Broadcast(network.EncodeGossipTx(tx))
	}
}

// setupRequestHandlers configures bidirectional request handlers.
// A request names its type by its first byte; one that names none is refused.
func (n *Node) setupRequestHandlers() {
	n.network.OnRequest(func(peer *network.Peer, data []byte) ([]byte, error) {
		// Handle attestation requests (tags 0x01-0x03)
		if aggregation.IsAttestationRequest(data) {
			if n.attHandler == nil {
				return nil, fmt.Errorf("no attestation handler")
			}
			return n.attHandler.HandleRequest(peer, data)
		}

		if network.IsClientMessage(data) {
			return n.handleClientMessage(data)
		}

		return nil, fmt.Errorf("unknown request type")
	})
}

// setupValidatorPredicate tells the network layer which peers are validators, the ones
// it serves first and never refuses: those with a stake, registered or holding objects in
// the epoch under way, since one that leaves serves until the epoch ends. Any other peer
// presenting a certificate is let in as a guest: a node must hear the gossip to become a
// validator, and its vertices weigh nothing until then.
func (n *Node) setupValidatorPredicate() {
	dag := n.dag

	n.network.SetValidatorPredicate(func(pubKey ed25519.PublicKey) bool {
		return hasStake(consensus.Hash(pubKey), dag.ValidatorSet(), dag.EpochHolders())
	})
}

// hasStake reports whether a key has a stake, its own or delegated, in one of the sets.
// Being a member is not enough: registering is free, so whoever makes keys by the thousand
// could register them all.
func hasStake(key consensus.Hash, sets ...*consensus.ValidatorSet) bool {
	for _, set := range sets {
		if v := set.Get(key); v != nil && (v.SelfStake > 0 || v.DelegatedTotal > 0) {
			return true
		}
	}

	return false
}

// setupValidatorCallback configures what the network learns from the validator set: who is
// a validator, and the address of each new one, which this node connects to.
func (n *Node) setupValidatorCallback() {
	n.setupValidatorPredicate()

	myPubkey := n.cfg.PrivateKey.Public().(ed25519.PublicKey)

	n.dag.OnValidatorAdded(func(info *consensus.ValidatorInfo) {
		// Don't connect to self
		if bytes.Equal(info.Pubkey[:], myPubkey) {
			return
		}

		logger.Info("new validator registered",
			"pubkey", hex.EncodeToString(info.Pubkey[:8]),
			"quic", info.QUICAddr,
		)

		// Connect to the new validator if we have their address
		if info.QUICAddr != "" {
			go n.connectToValidator(info)
		}
	})
}

// connectToValidator establishes a connection to a new validator with retry logic.
// Retries are needed because the target validator's listener might not be up yet.
func (n *Node) connectToValidator(info *consensus.ValidatorInfo) {
	maxRetries := 5
	retryDelay := 2 * time.Second

	for attempt := 0; attempt < maxRetries; attempt++ {
		// Check if already connected
		if n.network.GetPeer(info.Pubkey[:]) != nil {
			return
		}

		peer, err := n.network.Connect(info.QUICAddr)
		if err == nil {
			logger.Info("connected to validator",
				"pubkey", hex.EncodeToString(info.Pubkey[:8]),
				"addr", peer.Address(),
			)
			return
		}

		if attempt < maxRetries-1 {
			logger.Debug("retrying validator connection",
				"pubkey", hex.EncodeToString(info.Pubkey[:8]),
				"attempt", attempt+1,
				"error", err,
			)
			time.Sleep(retryDelay)
		} else {
			logger.Warn("failed to connect to validator after retries",
				"pubkey", hex.EncodeToString(info.Pubkey[:8]),
				"addr", info.QUICAddr,
				"attempts", maxRetries,
			)
		}
	}
}
