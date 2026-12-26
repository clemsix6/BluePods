package main

import (
	"BluePods/internal/events"
	"BluePods/internal/logger"
)

// THE ROUTING RULE, and why it is not a hole in the join gate.
//
// A node handed --bootstrap-addr is not necessarily joining. It may be
// restarting over the data directory it has been committing into for weeks,
// with the same flags its supervisor has always passed. The two are different
// events and take different paths:
//
//   - EMPTY DIRECTORY: the node has nothing, so everything it will hold comes
//     from a peer. That is FOREIGN state, and adopting it is exactly what the
//     checkpoint gate exists to police (see checkpoint.go): the source must not
//     be allowed to supply both the state and the authority that judges it.
//     runJoin, performSync, verifySyncedState.
//
//   - ADOPTED STATE (consensus.AdoptedNetwork): the node already owns the
//     committed history in this directory, either because it originated it
//     (the genesis write of a founder) or because it proved it before going
//     live on it. It is its own witness: it lived that history, so there is
//     no foreign claim to judge and nothing to fetch. It boots from local
//     state and catches up the ordinary way, through gossip and the vertex
//     fetcher, with every vertex it ingests fully validated.
//
// Routing a restart through the join gate is not merely redundant, it is
// unsatisfiable: the gate requires a stake quorum of live validators to attest
// the state, and after a full-cluster extinction the FIRST node back can never
// see one — every peer is down, precisely because that is what extinction
// means. Requiring it would make recovery impossible by construction.
//
// decideStart settles it, on the adoption record alone and never on the presence
// of committed state: a join the gate refused leaves committed state behind too,
// and resuming that would hand a rejected snapshot the acceptance it was denied.

// runResume runs a node that boots from the committed state it already owns:
// it syncs nothing, verifies nothing and overwrites nothing, it rejoins the
// mesh and catches up from where it stopped. The DAG is already built from the
// data directory by the time this runs, commit cursor, epoch state, live
// validator set and index included.
//
// No registration is submitted. This node is in the live set or it left it, and
// registering would announce a membership change nobody asked for; the founders of
// the network file are not read as members again either.
func (n *Node) runResume() error {
	logger.Info("resuming from local committed state",
		"round", n.dag.LastCommittedRound(),
		"validators", n.dag.ValidatorSet().Len(),
		"upstream_unused", n.cfg.BootstrapAddr,
	)

	if err := n.enterMesh(); err != nil {
		return err
	}

	events.NodeResumed(n.dag.LastCommittedRound())
	events.NodeReady(n.dag.LastCommittedRound())

	return nil
}
