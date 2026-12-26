package client

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"path/filepath"
	"testing"

	"github.com/zeebo/blake3"
)

var (
	signerCoin      = [32]byte{0x0C} // signerCoin is the coin the wallet tracks
	signerObject    = [32]byte{0x0B} // signerObject is the object the fake node serves
	signerRecipient = [32]byte{0x0D} // signerRecipient is a key or an object to move to
)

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

// sponsor submits an operation of sender's that payer pays for.
func sponsor(c *Client, sender, payer *Wallet) error {
	op := SponsoredOp{Pod: testPod(), FuncName: "create_object", Args: []byte{1, 2, 3}, CreatedReps: []uint16{1}}

	signed, err := sender.SignSponsoredOp(op, payer.Pubkey(), signerCoin, 7)
	if err != nil {
		return err
	}

	_, err = payer.SubmitSponsored(c, signed)

	return err
}

// TestSigner_SameBytesAsBefore checks the transactions of a wallet are, byte for byte, those
// recorded before a wallet signed through a Signer.
func TestSigner_SameBytesAsBefore(t *testing.T) {
	for name, call := range signingCalls {
		node := signerNode()
		w := NewWalletFromKey(signerKey(1))
		w.coins[signerCoin] = &CoinInfo{ID: signerCoin, Version: 3}

		if err := call(w, clientOf(t, node)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if sent := node.received(); len(sent) != 1 || hex.EncodeToString(sent[0]) != signedBytes[name] {
			t.Errorf("%s: sent %x, want once %s", name, sent, signedBytes[name])
		}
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

		if err := call(walletOf(signer), clientOf(t, node)); err != nil {
			t.Fatalf("%s: %v", name, err)
		}

		if len(signer.asked) != 1 {
			t.Fatalf("%s: asked %d times, want once", name, len(signer.asked))
		}

		tx, message := signer.asked[0][0], signer.asked[0][1]
		if hash := blake3.Sum256(tx); !bytes.Equal(hash[:], message) {
			t.Errorf("%s: the message is not the hash of the transaction shown", name)
		}

		if sent := node.received(); len(sent) != 1 || hex.EncodeToString(sent[0]) != signedBytes[name] {
			t.Errorf("%s: sent %x, want once %s", name, sent, signedBytes[name])
		}
	}
}

// TestSigner_RefusalStopsTheSubmission checks nothing leaves when the signer says no, and
// that its reason reaches the caller.
func TestSigner_RefusalStopsTheSubmission(t *testing.T) {
	refusal := errors.New("the user said no")

	for name, call := range signingCalls {
		node := signerNode()
		signer := newScriptedSigner(func([]byte) ([]byte, error) { return nil, refusal })

		if err := call(walletOf(signer), clientOf(t, node)); !errors.Is(err, refusal) {
			t.Errorf("%s: error = %v, want the signer's", name, err)
		}

		if sent := node.received(); len(sent) != 0 {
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

			if err := call(walletOf(newScriptedSigner(sign)), clientOf(t, node)); err == nil {
				t.Errorf("%s, %s: accepted", name, answer)
			}

			if sent := node.received(); len(sent) != 0 {
				t.Errorf("%s, %s: %d transactions sent", name, answer, len(sent))
			}
		}
	}
}

// TestSigner_WithoutItsSecret checks what needs the private key itself says so when the
// signer keeps it.
func TestSigner_WithoutItsSecret(t *testing.T) {
	node := signerNode()
	w := walletOf(newScriptedSigner(nil))
	path := filepath.Join(t.TempDir(), "wallet.json")

	if err := w.Save(path); !errors.Is(err, errNoSecret) {
		t.Errorf("save: error = %v, want %v", err, errNoSecret)
	}

	if err := w.RegisterValidator(clientOf(t, node), "127.0.0.1:9000", [32]byte{}); !errors.Is(err, errNoSecret) {
		t.Errorf("register: error = %v, want %v", err, errNoSecret)
	}

	if sent := node.received(); len(sent) != 0 {
		t.Errorf("%d transactions sent", len(sent))
	}
}
