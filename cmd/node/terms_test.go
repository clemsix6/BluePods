package main

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// agedTestNode returns a single-validator node that has left its first epoch, and the
// epoch it had reached by then.
func agedTestNode(t *testing.T) (*Node, uint64) {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}

	n, db := bootstrapTestNode(t, t.TempDir(), key)
	n.dag.Close()

	validators := consensus.NewValidatorSet([]consensus.Hash{consensus.Hash(key.Public().(ed25519.PublicKey))})
	opts := append([]consensus.Option{consensus.WithBootstrap(), consensus.WithEpochLength(1)}, n.committedStateOpts()...)
	n.dag = consensus.New(db, validators, nil, n.systemPod, 0, key, nil, opts...)
	n.dag.SetFeeSystem(n.state, n.feeParams(), nil)
	n.seedGenesisState()
	n.dag.Start()
	t.Cleanup(func() { n.dag.Close(); _ = db.Close() })

	for deadline := time.Now().Add(30 * time.Second); n.dag.Epoch() == 0; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the node never left its first epoch")
		}
	}

	return n, n.dag.Epoch()
}

// TestFaucet_SignsForTheCurrentEpoch asks an aged node's faucet for coins: signed for
// the first epoch, the transfer would sooner or later be over before it was sent.
func TestFaucet_SignsForTheCurrentEpoch(t *testing.T) {
	n, epoch := agedTestNode(t)

	tx := types.GetRootAsAttestedTransaction(n.buildFaucetTx(&network.FaucetRequest{Pubkey: [32]byte{0x01}, Amount: 1}), 0).Transaction(nil)
	if least := genesis.NewTerms(epoch).ValidUntil; tx.ValidUntil() < least {
		t.Errorf("valid until epoch %d for a node past epoch %d, want at least %d", tx.ValidUntil(), epoch, least)
	}
}

// TestRegistration_SignsForTheCurrentEpoch has an aged node register with another one:
// signed for the first epoch, a registration would be refused on any network older than
// a transaction's lifetime.
func TestRegistration_SignsForTheCurrentEpoch(t *testing.T) {
	n, epoch := agedTestNode(t)

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	target, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create the target node: %v", err)
	}
	if err := target.Start(); err != nil {
		t.Fatalf("start the target node: %v", err)
	}
	t.Cleanup(func() { _ = target.Close() })

	received := make(chan []byte, 1)
	target.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) {
		req, err := network.DecodeSubmitTx(data)
		if err != nil {
			return nil, err
		}
		received <- bytes.Clone(req.Body)

		return network.EncodeSubmitTxResp(&network.SubmitTxResponse{Hash: make([]byte, 32)}), nil
	})

	n.cfg.RegistrationAddr = target.Addr()
	if err := n.registerAsValidator(); err != nil {
		t.Fatalf("register: %v", err)
	}

	tx := types.GetRootAsTransaction(<-received, 0)
	if least := genesis.NewTerms(epoch).ValidUntil; tx.ValidUntil() < least {
		t.Errorf("valid until epoch %d for a node past epoch %d, want at least %d", tx.ValidUntil(), epoch, least)
	}
}
