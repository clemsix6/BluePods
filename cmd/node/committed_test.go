package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"testing"
	"time"

	"BluePods/internal/consensus"
	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// buildUnpayableTx builds a well-formed transaction that commits as refused, which
// reaches the committed stream like any other. It returns its hash too.
func buildUnpayableTx(t *testing.T, key ed25519.PrivateKey, number int) ([]byte, consensus.Hash) {
	t.Helper()

	args := binary.BigEndian.AppendUint64(nil, uint64(number))
	data := genesis.BuildAttestedTx(key, consensus.Hash{0x09}, "nothing", args, nil, 1, nil)

	var hash consensus.Hash
	copy(hash[:], types.GetRootAsAttestedTransaction(data, 0).Transaction(nil).HashBytes())

	return data, hash
}

// waitForOutcomes waits for every transaction to leave the committed stream, and
// fails if the node stops making progress first.
func waitForOutcomes(t *testing.T, n *Node, hashes []consensus.Hash) {
	t.Helper()

	deadline := time.Now().Add(10 * time.Second)
	for i, hash := range hashes {
		for {
			if state, _ := n.txIndex.get(hash); state == network.TxStateFailed {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the node is stuck: %d transactions out of %d came out of the commit", i, len(hashes))
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
}

// TestCommitLargerThanTheStreamBuffer commits, in one round, more transactions
// than the committed stream holds. The commit loop then waits for the reader, so
// the reader must never wait for the commit loop.
func TestCommitLargerThanTheStreamBuffer(t *testing.T) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	n, db := unstartedTestNode(t, t.TempDir(), key)
	defer db.Close()
	defer n.dag.Close()

	n.seedGenesisState()

	// Out of the live set the node produces nothing, so every submission waits.
	live := n.dag.ValidatorSet()
	self := live.Get(deriveOwner(key))
	live.Remove(self.Pubkey)

	stream := cap(n.dag.Committed())
	hashes := make([]consensus.Hash, stream+stream/2)
	for i := range hashes {
		var tx []byte
		tx, hashes[i] = buildUnpayableTx(t, key, i)
		n.dag.SubmitTx(tx)
	}

	// Back in it, its next vertex takes them all.
	go n.processCommitted()
	live.AddWithStake(self.Pubkey, self.QUICAddr, self.BLSPubkey, self.SelfStake, 0, false)
	n.dag.Start()
	waitForOutcomes(t, n, hashes)

	n.txIndex.mu.RLock()
	defer n.txIndex.mu.RUnlock()
	for _, hash := range hashes {
		if got, want := n.txIndex.entries[hash].round, n.txIndex.entries[hashes[0]].round; got != want {
			t.Fatalf("transactions of one round are recorded at rounds %d and %d", want, got)
		}
	}
}

// TestCommittedStreamIsReadFromTheStart checks that a node reads its committed
// stream as soon as its DAG exists. A restarted node commits what it finds on disk
// long before it is done rejoining the network, and would stop on a full stream.
func TestCommittedStreamIsReadFromTheStart(t *testing.T) {
	n := newFetchTestNode(t)
	n.cfg.Bootstrap = true
	if err := n.initConsensus(); err != nil {
		t.Fatalf("initConsensus: %v", err)
	}
	defer n.dag.Close()

	const before = 3
	waitForCommit(t, n.dag, 0, before)
	tx, hash := buildUnpayableTx(t, n.cfg.PrivateKey, 0)
	n.dag.SubmitTx(tx)
	waitForOutcomes(t, n, []consensus.Hash{hash})

	n.txIndex.mu.RLock()
	defer n.txIndex.mu.RUnlock()
	if got := n.txIndex.entries[hash].round; got < before || got >= n.dag.LastCommittedRound() {
		t.Errorf("transaction recorded at round %d, want the round that committed it, between %d and the cursor", got, before)
	}
}
