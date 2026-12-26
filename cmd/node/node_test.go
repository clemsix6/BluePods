package main

import (
	"testing"

	"BluePods/internal/consensus"
)

// TestOnlyGenesisAdoptsWithoutProof starts nodes with no upstream over the directory a
// refused join left behind. runBootstrap is not only the path of a founder, it is Run's
// own fallthrough: retrying a refused join without --bootstrap-addr takes it. Nothing on
// it may turn that residue into the node's own state, or every later start would resume
// from it. A founder refuses such a directory rather than writing its genesis over it.
func TestOnlyGenesisAdoptsWithoutProof(t *testing.T) {
	for name, bootstrap := range map[string]bool{"fallthrough": false, "founder": true} {
		t.Run(name, func(t *testing.T) {
			dir := committedDataDir(t, false)
			n, free := newFetchTestNodeAt(t, dir, testNodeKey(t))
			defer free()
			n.cfg.Bootstrap = bootstrap
			supply := n.state.TotalSupply()

			err := n.initConsensus()
			defer n.dag.Close()

			if (err != nil) != bootstrap {
				t.Errorf("start over the residue: %v", err)
			}
			if _, ok := consensus.AdoptedNetwork(n.storage); ok || n.state.TotalSupply() != supply {
				t.Errorf("the residue was adopted (%v) or written over", ok)
			}
		})
	}
}
