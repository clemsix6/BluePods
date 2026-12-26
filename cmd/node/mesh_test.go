package main

import (
	"bytes"
	"crypto/ed25519"
	"testing"
	"time"

	"BluePods/internal/consensus"
)

// TestHasStake_IsWhatMakesAValidatorKnown checks who the network serves first: whoever has
// a stake, in either set, and nobody else.
func TestHasStake_IsWhatMakesAValidatorKnown(t *testing.T) {
	bonded, delegated, jailed, leaving, free, stranger := consensus.Hash{1}, consensus.Hash{2}, consensus.Hash{3}, consensus.Hash{4}, consensus.Hash{5}, consensus.Hash{6}

	live := consensus.NewValidatorSet([]consensus.Hash{free})
	live.AddWithStake(bonded, "", [48]byte{}, 1, 0, false)
	live.AddWithStake(delegated, "", [48]byte{}, 0, 1, false)
	live.AddWithStake(jailed, "", [48]byte{}, 1, 0, true)

	holders := consensus.NewValidatorSet([]consensus.Hash{free})
	holders.AddWithStake(leaving, "", [48]byte{}, 1, 0, false)

	for name, tc := range map[string]struct {
		key  consensus.Hash // key is the peer asked about
		want bool           // want is whether it is a known validator
	}{
		"own stake":                          {bonded, true},
		"delegated stake":                    {delegated, true},
		"jailed, its stake still locked":     {jailed, true},
		"gone, but serving until epoch ends": {leaving, true},
		"registered for free":                {free, false},
		"unknown":                            {stranger, false},
	} {
		if got := hasStake(tc.key, live, holders); got != tc.want {
			t.Errorf("%s: %v, want %v", name, got, tc.want)
		}
	}
}

// TestValidatorsAreServedFirst checks a node built the way a running one is tells its
// network who has a stake: among many peers, the validator is the first one asked.
func TestValidatorsAreServedFirst(t *testing.T) {
	const strangers = 15

	validator := newFetchTestNode(t)
	key := validator.cfg.PrivateKey.Public().(ed25519.PublicKey)

	node := newFetchTestNode(t)
	err := node.initConsensusForListener(&snapshotResult{
		validators: []*consensus.ValidatorInfo{{Pubkey: consensus.Hash(key), SelfStake: 1}},
	})
	if err != nil {
		t.Fatalf("listener init: %v", err)
	}
	t.Cleanup(func() { node.dag.Close() })
	if err := node.network.Start(); err != nil {
		t.Fatalf("start network: %v", err)
	}

	for i := range strangers + 1 {
		peer := validator
		if i < strangers {
			peer = newFetchTestNode(t)
		}
		if _, err := peer.network.Connect(node.network.Addr()); err != nil {
			t.Fatalf("connect: %v", err)
		}
	}

	for deadline := time.Now().Add(5 * time.Second); node.network.ConnectedPeers() <= strangers; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the peers never connected")
		}
	}

	if first := node.network.Peers()[0]; !bytes.Equal(first.PublicKey(), key) {
		t.Fatal("a stranger is asked before the validator")
	}
}
