package client

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"path/filepath"
	"testing"

	"github.com/zeebo/blake3"

	"BluePods/internal/genesis"
	"BluePods/internal/types"
)

var (
	signerCoin      = [32]byte{0x0C} // signerCoin is the coin the wallet tracks
	signerObject    = [32]byte{0x0B} // signerObject is the object the fake node serves
	signerRecipient = [32]byte{0x0D} // signerRecipient is a key or an object to move to
)

// signerLastEpoch is the last epoch of the sponsored calls.
const signerLastEpoch = 7

// signerKey returns a fixed key, another one for each n.
func signerKey(n byte) ed25519.PrivateKey {
	return ed25519.NewKeyFromSeed(bytes.Repeat([]byte{n}, ed25519.SeedSize))
}

// signerNode returns a fake node that serves signerObject.
func signerNode() *fakeNode {
	return &fakeNode{objects: map[[32]byte][]byte{signerObject: objectBytes(signerObject, 5, 0)}}
}

// signingCalls are calls that build, sign and submit one transaction each, with fixed
// arguments.
var signingCalls = map[string]func(w *Wallet, c *Client) error{
	"split": func(w *Wallet, c *Client) error {
		_, _, err := w.Split(c, signerCoin, 250, signerRecipient)
		return err
	},
	"transfer": func(w *Wallet, c *Client) error {
		_, err := w.Transfer(c, signerCoin, signerRecipient)
		return err
	},
	"set object": func(w *Wallet, c *Client) error {
		_, err := w.SetObject(c, signerObject, []byte("content"), signerCoin)
		return err
	},
	"reparent": func(w *Wallet, c *Client) error {
		_, err := w.Reparent(c, signerObject, signerRecipient, signerCoin)
		return err
	},
	"domain register": func(w *Wallet, c *Client) error {
		_, err := w.DomainRegister(c, "alpha", signerObject, 10, signerCoin)
		return err
	},
	"deregister validator": func(w *Wallet, c *Client) error {
		return w.DeregisterValidator(c)
	},
	"sponsored": func(w *Wallet, c *Client) error {
		return sponsor(c, w, NewWalletFromKey(signerKey(2)))
	},
	"sponsor": func(w *Wallet, c *Client) error {
		return sponsor(c, NewWalletFromKey(signerKey(2)), w)
	},
}

// signerOp is the operation of the sponsored calls.
func signerOp() SponsoredOp {
	return SponsoredOp{Pod: testPod(), FuncName: "create_object", Args: []byte{1, 2, 3}, CreatedReps: []uint16{1}}
}

// sponsor submits an operation of sender's that payer pays for.
func sponsor(c *Client, sender, payer *Wallet) error {
	signed, err := sender.SignSponsoredOp(signerOp(), payer.Pubkey(), signerCoin, signerLastEpoch)
	if err != nil {
		return err
	}

	_, err = payer.SubmitSponsored(c, signed)

	return err
}

// fixedBuilds build the transactions of signingCalls under given terms, sponsored ones apart.
var fixedBuilds = map[string]func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error){
	"split": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return w.buildCoinTx(terms, testPod(), "split", encodeSplitArgs(250, signerRecipient), []uint16{0}, signerCoin, 3)
	},
	"transfer": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return w.buildOpsTx(terms, buildMutableRef(signerCoin, 3), signerCoin, reparentOpFor(signerCoin, keyRootKind, signerRecipient[:]))
	},
	"set object": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return w.buildObjectTx(terms, testPod(), "set_object", encodeSetObjectArgs(signerObject, []byte("content")), nil, buildMutableRef(signerObject, 5), signerCoin)
	},
	"reparent": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return w.buildOpsTx(terms, buildMutableRef(signerObject, 5), signerCoin, reparentOpFor(signerObject, objectParentKind, signerRecipient[:]))
	},
	"domain register": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return w.buildOpsTx(terms, nil, signerCoin, genesis.DeclaredOp{Kind: domainRegisterOpKind, Name: "alpha", ObjectID: signerObject[:], TermEpochs: 10})
	},
	"deregister validator": func(w *Wallet, terms genesis.Terms) ([]byte, [32]byte, error) {
		return buildSignedTx(w.signer, terms, testPod(), "deregister_validator", nil, nil, nil, nil, nil, nil)
	},
}

// TestSigner_SameBytesAsBefore checks the transactions of a wallet are, byte for byte, those
// recorded before a wallet signed through a Signer.
func TestSigner_SameBytesAsBefore(t *testing.T) {
	w, other := walletOf(keySigner{signerKey(1)}), walletOf(keySigner{signerKey(2)})

	built := map[string][]byte{"sponsored": sponsoredBytes(t, w, other), "sponsor": sponsoredBytes(t, other, w)}
	for name, build := range fixedBuilds {
		built[name], _ = mustBuild(t)(build(w, testTerms))
	}

	for name, want := range signedBytes {
		if got := hex.EncodeToString(built[name]); got != want {
			t.Errorf("%s: built %s, want %s", name, got, want)
		}
	}
}

// sponsoredBytes returns what payer submits for an operation sender signed under the nonce of
// testTerms.
func sponsoredBytes(t *testing.T, sender, payer *Wallet) []byte {
	t.Helper()

	terms := genesis.Terms{FeePayer: payer.pubKey, ValidUntil: signerLastEpoch, Nonce: testTerms.Nonce}

	_, sig, err := signTx(sender.signer, sender.pubKey, sponsoredBody(sender.pubKey, signerOp(), signerCoin, terms))
	if err != nil {
		t.Fatalf("sign as the sender: %v", err)
	}

	node := signerNode()
	signed := SignedSponsoredOp{Op: signerOp(), Sender: sender.pubKey, GasCoin: signerCoin, ValidUntil: terms.ValidUntil, Nonce: terms.Nonce, SenderSig: sig}

	if _, err := payer.SubmitSponsored(clientOf(node), signed); err != nil {
		t.Fatalf("submit as the sponsor: %v", err)
	}

	return node.submitted[0]
}

// checkSent checks a node received one transaction whose hash is the message signed, and that
// it is what the same wallet builds again under the terms it carries.
func checkSent(t *testing.T, name string, node *fakeNode, w *Wallet, message []byte) {
	t.Helper()

	if len(node.submitted) != 1 {
		t.Errorf("%s: sent %d transactions, want one", name, len(node.submitted))
		return
	}

	sent := types.GetRootAsTransaction(node.submitted[0], 0)
	if !bytes.Equal(sent.HashBytes(), message) {
		t.Errorf("%s: the transaction sent is not the one signed", name)
	}

	build, ok := fixedBuilds[name]
	if !ok {
		return
	}

	if again, _ := mustBuild(t)(build(w, genesis.ExtractTerms(sent))); !bytes.Equal(again, node.submitted[0]) {
		t.Errorf("%s: sent %x, want %x", name, node.submitted[0], again)
	}
}

// mustBuild returns a function that unwraps what a build returns, and fails the test on an
// error.
func mustBuild(t *testing.T) func(tx []byte, hash [32]byte, err error) ([]byte, [32]byte) {
	return func(tx []byte, hash [32]byte, err error) ([]byte, [32]byte) {
		t.Helper()

		if err != nil {
			t.Fatalf("build transaction: %v", err)
		}

		return tx, hash
	}
}

// scriptedSigner signs with a function of the test's, and keeps what it is asked to sign.
type scriptedSigner struct {
	keySigner                                      // keySigner gives the public key
	sign      func(message []byte) ([]byte, error) // sign answers in place of the key
	asked     [][2][]byte                          // asked holds each transaction with its message
}

// Sign keeps the request and answers as scripted.
func (s *scriptedSigner) Sign(tx, message []byte) ([]byte, error) {
	s.asked = append(s.asked, [2][]byte{bytes.Clone(tx), bytes.Clone(message)})

	return s.sign(message)
}

// newScriptedSigner returns a signer whose answers sign gives, or its key when sign is nil.
func newScriptedSigner(sign func(message []byte) ([]byte, error)) *scriptedSigner {
	s := &scriptedSigner{keySigner: keySigner{signerKey(1)}, sign: sign}
	if sign == nil {
		s.sign = func(message []byte) ([]byte, error) { return s.keySigner.Sign(nil, message) }
	}

	return s
}

// walletOf returns a wallet over a signer, that tracks signerCoin.
func walletOf(s Signer) *Wallet {
	w := NewWalletFromSigner(s)
	w.coins[signerCoin] = &CoinInfo{ID: signerCoin, Version: 3}

	return w
}

// TestSigner_SeesTheTransactionItSigns checks a signer is handed the unsigned transaction
// whose hash it signs, and that a wallet over it sends what a wallet over the key would.
func TestSigner_SeesTheTransactionItSigns(t *testing.T) {
	for name, call := range signingCalls {
		node := signerNode()
		signer := newScriptedSigner(nil)

		if err := call(walletOf(signer), clientOf(node)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if len(signer.asked) != 1 {
			t.Fatalf("%s: asked %d times, want once", name, len(signer.asked))
		}

		tx, message := signer.asked[0][0], signer.asked[0][1]
		if hash := blake3.Sum256(tx); !bytes.Equal(hash[:], message) {
			t.Errorf("%s: the message is not the hash of the transaction shown", name)
		}

		checkSent(t, name, node, walletOf(keySigner{signerKey(1)}), message)
	}
}

// TestSigner_RefusalStopsTheSubmission checks nothing leaves when the signer says no, and
// that its reason reaches the caller.
func TestSigner_RefusalStopsTheSubmission(t *testing.T) {
	refusal := errors.New("the user said no")

	for name, call := range signingCalls {
		node := signerNode()
		signer := newScriptedSigner(func([]byte) ([]byte, error) { return nil, refusal })

		if err := call(walletOf(signer), clientOf(node)); !errors.Is(err, refusal) {
			t.Errorf("%s: error = %v, want the signer's", name, err)
		}

		if sent := node.submitted; len(sent) != 0 {
			t.Errorf("%s: %d transactions sent", name, len(sent))
		}
	}
}

// TestSigner_WrongSignatureIsNotSent checks a signature that does not verify stays here,
// whatever its length.
func TestSigner_WrongSignatureIsNotSent(t *testing.T) {
	stranger := keySigner{signerKey(9)}

	answers := map[string]func(message []byte) ([]byte, error){
		"zeros":       func([]byte) ([]byte, error) { return make([]byte, ed25519.SignatureSize), nil },
		"another key": func(message []byte) ([]byte, error) { return stranger.Sign(nil, message) },
		"nothing":     func([]byte) ([]byte, error) { return nil, nil },
	}

	for answer, sign := range answers {
		for name, call := range signingCalls {
			node := signerNode()

			if err := call(walletOf(newScriptedSigner(sign)), clientOf(node)); err == nil {
				t.Errorf("%s, %s: accepted", name, answer)
			}

			if sent := node.submitted; len(sent) != 0 {
				t.Errorf("%s, %s: %d transactions sent", name, answer, len(sent))
			}
		}
	}
}

// TestSigner_WithoutItsSecretIsNotSaved checks a wallet whose signer keeps the private key
// says it cannot be saved, instead of writing a file without a key.
func TestSigner_WithoutItsSecretIsNotSaved(t *testing.T) {
	w := walletOf(newScriptedSigner(nil))
	path := filepath.Join(t.TempDir(), "wallet.json")

	if err := w.Save(path); !errors.Is(err, errNoSecret) {
		t.Errorf("save: error = %v, want %v", err, errNoSecret)
	}
}
