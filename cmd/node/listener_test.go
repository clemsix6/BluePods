package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"
)

// TestListenerRequiresANetworkToFollow accepts a listener only with the address of a
// network that somebody else founded.
func TestListenerRequiresANetworkToFollow(t *testing.T) {
	const upstream = "10.0.0.1:9000"

	for name, tc := range map[string]struct {
		cfg      Config
		accepted bool
	}{
		"with an upstream":    {Config{Listener: true, BootstrapAddr: upstream}, true},
		"without an upstream": {Config{Listener: true}, false},
		"founding a network":  {Config{Listener: true, Bootstrap: true, BootstrapAddr: upstream}, false},
		"not a listener":      {Config{Bootstrap: true}, true},
	} {
		if err := tc.cfg.validateListener(); (err == nil) != tc.accepted {
			t.Errorf("%s: accepted=%v, want %v (%v)", name, err == nil, tc.accepted, err)
		}
	}
}

// TestListenerModeSurvivesARestart restarts a network's only validator over its own
// state, as a validator then in listener mode. Only the first may produce: its key
// is still in the validator set, so nothing but the mode holds the second back.
func TestListenerModeSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	founder, db := bootstrapTestNode(t, dir, key)
	founder.seedGenesisState()
	waitForCommit(t, founder.dag, founder.dag.LastCommittedRound(), 1)
	founder.dag.Close()
	db.Close()

	if !producesAfterRestart(t, dir, key, false) {
		t.Fatal("the restarted validator produced nothing: this test proves nothing")
	}
	if producesAfterRestart(t, dir, key, true) {
		t.Error("a node restarted in listener mode produced a vertex")
	}
}

// producesAfterRestart restarts a node over dir and reports whether its round moves,
// which takes a vertex of its own when it is the only validator.
func producesAfterRestart(t *testing.T, dir string, key ed25519.PrivateKey, listener bool) bool {
	t.Helper()

	n, stop := newFetchTestNodeAt(t, dir, key)
	defer stop()
	n.cfg.MinValidators = 1
	n.cfg.Listener = listener

	if err := n.initConsensus(); err != nil {
		t.Fatalf("init consensus: %v", err)
	}
	defer n.dag.Close()

	start := n.dag.Round()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if n.dag.Round() > start {
			return true
		}
	}

	return false
}
