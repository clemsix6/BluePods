package main

import "BluePods/internal/consensus"

// consensusOptions returns the options every consensus engine of this node is built
// with, whether it starts from the network file, resumes, syncs or listens. It is the
// one place that builds them: a path adds only what describes the state it starts from.
//
// What decides consensus comes from the network file, or is a constant of the protocol,
// as the fee schedule is. A path that passed another value, or forgot one, would build
// a node that freezes other committees or charges other fees than the rest of the
// network, and nothing would say so before they split.
func (n *Node) consensusOptions() []consensus.Option {
	opts := append(n.committedStateOpts(),
		consensus.WithEpochLength(n.cfg.Network.EpochLength),
		consensus.WithMaxChurnPerEpoch(n.cfg.Network.MaxChurn),
	)

	// These two are the node's own business: how widely it gossips, and whether it
	// produces at all. They are here because no path may lose them either.
	if n.cfg.GossipFanout > 0 {
		opts = append(opts, consensus.WithGossipFanout(n.cfg.GossipFanout))
	}

	if n.cfg.Listener {
		opts = append(opts, consensus.WithListenerMode())
	}

	return opts
}
