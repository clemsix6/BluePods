package main

import (
	"crypto/ed25519"
	"testing"
	"time"

	"BluePods/internal/consensus"
)

// TestJoinerCountsItselfWithItsPeers checks that a joining node enters its own validator
// set through the round that commits its registration, as it enters everyone else's.
// Fees and deposits are computed over that set: a node that counted itself any earlier
// would charge other amounts than its peers for the same transactions.
func TestJoinerCountsItselfWithItsPeers(t *testing.T) {
	founder := newFetchTestNode(t)
	founder.cfg.Bootstrap = true
	if err := founder.initConsensus(); err != nil {
		t.Fatalf("founder: %v", err)
	}
	defer founder.dag.Close()
	founder.setupRequestHandlers()
	if err := founder.network.Start(); err != nil {
		t.Fatalf("founder network: %v", err)
	}

	joiner := newFetchTestNode(t)
	joiner.cfg.Network = founder.cfg.Network
	joiner.cfg.BootstrapAddr = founder.network.Addr()
	if err := joiner.initConsensus(); err != nil {
		t.Fatalf("joiner: %v", err)
	}
	defer joiner.dag.Close()

	if err := joiner.registerAsValidator(); err != nil {
		t.Fatalf("register: %v", err)
	}

	var self consensus.Hash
	copy(self[:], joiner.cfg.PrivateKey.Public().(ed25519.PublicKey))
	if joiner.dag.ValidatorSet().Contains(self) {
		t.Fatal("the joiner counts itself before any round committed its registration")
	}

	for deadline := time.Now().Add(30 * time.Second); !founder.dag.ValidatorSet().Contains(self); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the registration never committed")
		}
	}
}
