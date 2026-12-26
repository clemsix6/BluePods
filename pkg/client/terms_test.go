//go:build !js

package client

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"sync"
	"testing"
	"time"

	"BluePods/internal/genesis"
	"BluePods/internal/network"
	"BluePods/internal/types"
)

// recordingNode is a node that announces an epoch of its choice and keeps every
// transaction it is handed.
type recordingNode struct {
	mu    sync.Mutex      // mu guards the other fields
	epoch uint64          // epoch is the one it announces
	mute  bool            // mute makes it leave status requests without an answer
	meet  *sync.WaitGroup // meet makes a status request wait for others, nil to answer at once
	kept  [][]byte        // kept are the submitted transactions, in order
	asked int             // asked counts the status requests
}

// newRecordingNode starts a node announcing the given epoch, and a client talking to it.
func newRecordingNode(t *testing.T, epoch uint64) (*recordingNode, *Client) {
	t.Helper()

	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	server, err := network.NewNode(network.Config{PrivateKey: key, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("create node: %v", err)
	}
	if err := server.Start(); err != nil {
		t.Fatalf("start node: %v", err)
	}
	t.Cleanup(func() { _ = server.Close() })

	node := &recordingNode{epoch: epoch}
	server.OnRequest(func(_ *network.Peer, data []byte) ([]byte, error) { return node.answer(data) })

	cli, err := NewClient(server.Addr(), testPod())
	if err != nil {
		t.Fatalf("create client: %v", err)
	}

	return node, cli
}

// answer serves the requests a submission makes. It knows no object, which leaves the
// checks on them to the validators.
func (n *recordingNode) answer(data []byte) ([]byte, error) {
	tag, err := network.MessageTag(data)
	if err != nil {
		return nil, err
	}

	n.mu.Lock()
	meet := n.meet
	n.mu.Unlock()

	if tag == network.MsgTagStatus && meet != nil {
		meet.Done()
		meet.Wait()
	}

	n.mu.Lock()
	defer n.mu.Unlock()

	switch tag {
	case network.MsgTagStatus:
		n.asked++
		if n.mute {
			return nil, errors.New("no answer")
		}

		return network.EncodeStatusResp(&network.StatusResponse{Epoch: n.epoch}), nil
	case network.MsgTagGetObject:
		return network.EncodeGetObjectResp(&network.GetObjectResponse{}), nil
	case network.MsgTagGetValidators:
		return network.EncodeGetValidatorsResp(&network.GetValidatorsResponse{Epoch: n.epoch}), nil
	}

	req, err := network.DecodeSubmitTx(data)
	if err != nil {
		return nil, err
	}

	n.kept = append(n.kept, bytes.Clone(req.Body))

	return network.EncodeSubmitTxResp(&network.SubmitTxResponse{Hash: make([]byte, 32)}), nil
}

// announce sets the epoch the node gives, or makes it give none.
func (n *recordingNode) announce(epoch uint64, mute bool) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.epoch, n.mute = epoch, mute
}

// waitForAll makes status requests wait until that many are there together.
func (n *recordingNode) waitForAll(requests int) {
	n.mu.Lock()
	defer n.mu.Unlock()

	n.meet = new(sync.WaitGroup)
	n.meet.Add(requests)
}

// received returns the i-th transaction handed to the node.
func (n *recordingNode) received(t *testing.T, i int) *types.Transaction {
	t.Helper()

	n.mu.Lock()
	defer n.mu.Unlock()
	if i >= len(n.kept) {
		t.Fatalf("the node received %d transactions, want at least %d", len(n.kept), i+1)
	}

	return types.GetRootAsTransaction(n.kept[i], 0)
}

// TestSubmit_LifetimeStartsAtTheNodesEpoch sends the same request twice to a node far
// from the first epoch. Signed for the first one, a transaction would be over before it
// was sent.
func TestSubmit_LifetimeStartsAtTheNodesEpoch(t *testing.T) {
	const epoch = 300

	node, cli := newRecordingNode(t, epoch)
	wallet := NewWallet()

	for range 2 {
		if _, err := wallet.DomainDelete(cli, "shop", [32]byte{0xEE}); err != nil {
			t.Fatalf("submit: %v", err)
		}
	}

	first, second := node.received(t, 0), node.received(t, 1)
	if want := genesis.NewTerms(epoch).ValidUntil; first.ValidUntil() != want || second.ValidUntil() != want {
		t.Errorf("valid until epochs %d and %d, want %d", first.ValidUntil(), second.ValidUntil(), want)
	}
	if bytes.Equal(first.HashBytes(), second.HashBytes()) {
		t.Error("the same request signed twice is one transaction: the second would be skipped")
	}
}

// TestSubmitSponsored_KeepsWhatTheSenderSigned has a sponsor co-sign two identical
// operations. Each must reach the node under the sender's own nonce and last epoch, or
// the sender's signature no longer covers it, and the two must stay distinct.
func TestSubmitSponsored_KeepsWhatTheSenderSigned(t *testing.T) {
	node, cli := newRecordingNode(t, 0)
	sender, sponsor := NewWallet(), NewWallet()
	op := SponsoredOp{Pod: testPod(), FuncName: "create_object", CreatedReps: []uint16{1}}

	for i := range 2 {
		signed, err := sender.SignSponsoredOp(op, sponsor.Pubkey(), [32]byte{0xAB}, 7)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}

		hash, err := sponsor.SubmitSponsored(cli, signed)
		if err != nil {
			t.Fatalf("submit: %v", err)
		}

		tx := node.received(t, i)
		if tx.Nonce() != signed.Nonce || tx.ValidUntil() != 7 || !bytes.Equal(tx.HashBytes(), hash[:]) {
			t.Errorf("sent nonce %d until epoch %d as %x, signed nonce %d until epoch 7 as %x", tx.Nonce(), tx.ValidUntil(), tx.HashBytes(), signed.Nonce, hash)
		}
		if !ed25519.Verify(sender.pubKey, hash[:], tx.SignatureBytes()) || !ed25519.Verify(sponsor.pubKey, hash[:], tx.SponsorSignatureBytes()) {
			t.Error("a signature does not cover the transaction sent")
		}
	}

	if bytes.Equal(node.received(t, 0).HashBytes(), node.received(t, 1).HashBytes()) {
		t.Error("two identical operations make one transaction: the second would be skipped")
	}
}

// TestSubmit_ABurstDoesNotAskForTheEpochEachTime signs transactions back to back. A node
// serves an address a limited number of requests, and drops the others without a word: a
// client that spent one on the epoch for each transaction would halve what it can send.
func TestSubmit_ABurstDoesNotAskForTheEpochEachTime(t *testing.T) {
	const burst = 40

	node, cli := newRecordingNode(t, 3)
	wallet := NewWallet()

	start := time.Now()
	for i := range burst {
		if _, err := wallet.DomainDelete(cli, "shop", [32]byte{0xEE}); err != nil {
			t.Fatalf("submit %d of %d: %v", i+1, burst, err)
		}
	}
	elapsed := time.Since(start)

	node.mu.Lock()
	defer node.mu.Unlock()

	// One request opens the client, and one more starts each period.
	if allowed := 2 + int(elapsed/epochFreshness); node.asked > allowed {
		t.Errorf("%d status requests for %d transactions in %v, want at most %d", node.asked, burst, elapsed, allowed)
	}
}

// TestSubmit_AnUnansweredEpochIsNotReplaced has the node stop answering once the epoch it
// gave is no longer fresh. The client must say so rather than sign with the old one, and
// ask again for the next transaction.
func TestSubmit_AnUnansweredEpochIsNotReplaced(t *testing.T) {
	node, cli := newRecordingNode(t, 3)
	wallet := NewWallet()

	submit := func() error {
		_, err := wallet.DomainDelete(cli, "shop", [32]byte{0xEE})
		return err
	}

	if err := submit(); err != nil {
		t.Fatalf("submit: %v", err)
	}

	cli.epochAt = cli.epochAt.Add(-epochFreshness)
	node.announce(40, true)
	if err := submit(); err == nil {
		t.Error("a transaction was signed without knowing the epoch")
	}

	node.announce(40, false)
	if err := submit(); err != nil {
		t.Fatalf("submit once the node answers again: %v", err)
	}
	if got, want := node.received(t, 1).ValidUntil(), genesis.NewTerms(40).ValidUntil; got != want {
		t.Errorf("valid until epoch %d, want %d", got, want)
	}
}

// TestSubmit_ASlowNodeIsAskedOnceByEach has several goroutines need the epoch at the same
// time, from a node that answers none before it has heard them all. One that kept the
// others waiting while it asked would make them add up their waits on a silent node.
func TestSubmit_ASlowNodeIsAskedOnceByEach(t *testing.T) {
	const callers = 4

	node, cli := newRecordingNode(t, 3)
	node.waitForAll(callers)

	var wg sync.WaitGroup
	for range callers {
		wg.Go(func() {
			if terms, err := cli.newTerms(); err != nil || terms.ValidUntil != genesis.NewTerms(3).ValidUntil {
				t.Errorf("got %+v, %v", terms, err)
			}
		})
	}
	wg.Wait()
}

// TestSubmit_EveryOperationOutlivesTheNodesEpoch sends one transaction of each kind to a
// node far from the first epoch. Whichever one signs for another epoch, or for the current
// one alone, is over before it commits.
func TestSubmit_EveryOperationOutlivesTheNodesEpoch(t *testing.T) {
	const epoch = 300

	node, cli := newRecordingNode(t, epoch)
	wallet := NewWallet()
	coin, other := [32]byte{0xC1}, [32]byte{0xC2}
	wallet.coins[coin] = &CoinInfo{ID: coin, Version: 1, Balance: 1000}

	operations := []struct {
		name string       // name is the wallet's operation
		send func() error // send submits it
	}{
		{"split", func() error { _, _, err := wallet.Split(cli, coin, 1, other); return err }},
		{"transfer", func() error { _, err := wallet.Transfer(cli, coin, other); return err }},
		{"create", func() error { _, _, err := wallet.CreateObject(cli, 0, []byte("x"), coin); return err }},
		{"bond", func() error { _, err := wallet.Bond(cli, coin, 1, 1); return err }},
		{"unbond", func() error { _, err := wallet.Unbond(cli, coin, 1, 1); return err }},
		{"delegate", func() error { _, _, err := wallet.Delegate(cli, coin, 1, other, 1); return err }},
		{"undelegate", func() error { _, err := wallet.Undelegate(cli, coin, 1, other); return err }},
		{"merge", func() error { _, err := wallet.Merge(cli, coin, 1, []*CoinInfo{{ID: other, Version: 1}}); return err }},
		{"domain", func() error { _, err := wallet.DomainDelete(cli, "shop", coin); return err }},
		{"register", func() error { return wallet.RegisterValidator(cli, "127.0.0.1:9000", [32]byte{}) }},
		{"deregister", func() error { return wallet.DeregisterValidator(cli) }},
	}

	for i, op := range operations {
		if err := op.send(); err != nil {
			t.Fatalf("%s: %v", op.name, err)
		}
		if last := node.received(t, i).ValidUntil(); last <= epoch || last > epoch+genesis.MaxTxLifetime {
			t.Errorf("%s: valid until epoch %d, signed during epoch %d", op.name, last, epoch)
		}
	}
}
