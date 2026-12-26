package client

import (
	"bytes"
	"errors"
	"slices"
	"testing"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

// TestDirect_PaysWithoutAttestations checks a payment between coins leaves as the wallet
// signed it: the raw transaction, byte for byte, and once.
func TestDirect_PaysWithoutAttestations(t *testing.T) {
	node := &fakeNode{objects: map[[32]byte][]byte{signerCoin: objectBytes(signerCoin, 3, 0)}}
	w := walletOf(keySigner{signerKey(1)})

	if _, _, err := w.Split(clientOf(node), signerCoin, 250, signerRecipient); err != nil {
		t.Fatalf("split: %v", err)
	}

	if len(node.submitted) != 1 {
		t.Fatalf("submitted %d transactions, want one", len(node.submitted))
	}

	terms := genesis.ExtractTerms(types.GetRootAsTransaction(node.submitted[0], 0))
	raw, _ := mustBuild(t)(w.buildCoinTx(terms, testPod(), "split", encodeSplitArgs(250, signerRecipient), []uint16{0}, signerCoin, 3))

	if !bytes.Equal(node.submitted[0], raw) {
		t.Errorf("submitted %x, want %x", node.submitted[0], raw)
	}
}

// TestDirect_RefusesWhatNeedsAttestations checks a write to an object only some validators
// keep is refused here, and never submitted without them.
func TestDirect_RefusesWhatNeedsAttestations(t *testing.T) {
	node := &fakeNode{objects: map[[32]byte][]byte{
		signerCoin:   objectBytes(signerCoin, 3, 0),
		signerObject: objectBytes(signerObject, 5, 3),
	}}
	w := walletOf(keySigner{signerKey(1)})

	if _, err := w.SetObject(clientOf(node), signerObject, []byte("content"), signerCoin); !errors.Is(err, ErrNeedsAttestations) {
		t.Errorf("error = %v, want %v", err, ErrNeedsAttestations)
	}

	if len(node.submitted) != 0 {
		t.Errorf("%d transactions submitted", len(node.submitted))
	}
}

// TestClient_ValidatorsComeFromTheNode checks the list is asked each time, with each
// validator's key and address.
func TestClient_ValidatorsComeFromTheNode(t *testing.T) {
	node := &fakeNode{}
	c := clientOf(node)

	for _, want := range [][]ValidatorInfo{{}, {{Pubkey: [32]byte{1}, QUICAddr: "127.0.0.1:9000"}, {Pubkey: [32]byte{2}}}} {
		node.validators = want

		got, err := c.Validators()
		if err != nil {
			t.Fatalf("validators: %v", err)
		}

		if !slices.Equal(got, want) {
			t.Errorf("validators = %v, want %v", got, want)
		}
	}
}
