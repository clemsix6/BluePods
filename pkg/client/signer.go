package client

import (
	"crypto/ed25519"
	"errors"
	"fmt"

	"github.com/zeebo/blake3"
)

// errNoSecret is returned by what needs the private key itself, for a wallet whose signer
// keeps it.
var errNoSecret = errors.New("the wallet's key is held by its signer, which does not give its secret")

// Signer holds a key and signs with it.
type Signer interface {
	// PublicKey returns the key signatures verify against, always the same.
	PublicKey() ed25519.PublicKey

	// Sign signs message. tx is the unsigned transaction it stands for, so that a
	// signer can show its user what it signs.
	Sign(tx, message []byte) ([]byte, error)
}

// keySigner signs with a private key held in memory.
type keySigner struct {
	key ed25519.PrivateKey // key is the private key
}

// PublicKey returns the public half of the key.
func (s keySigner) PublicKey() ed25519.PublicKey {
	return s.key.Public().(ed25519.PublicKey)
}

// Sign signs message, whatever the transaction is.
func (s keySigner) Sign(_, message []byte) ([]byte, error) {
	return ed25519.Sign(s.key, message), nil
}

// signTx has s sign an unsigned transaction on behalf of key, and returns the transaction's
// hash with the signature. A signature that does not verify is refused here: the network
// would drop the transaction without saying why.
func signTx(s Signer, key ed25519.PublicKey, unsigned []byte) ([32]byte, []byte, error) {
	hash := blake3.Sum256(unsigned)

	if len(key) != ed25519.PublicKeySize {
		return hash, nil, fmt.Errorf("the signer's public key is %d bytes, want %d", len(key), ed25519.PublicKeySize)
	}

	sig, err := s.Sign(unsigned, hash[:])
	if err != nil {
		return hash, nil, fmt.Errorf("sign:\n%w", err)
	}

	if !ed25519.Verify(key, hash[:], sig) {
		return hash, nil, errors.New("the signer returned a signature that does not verify")
	}

	return hash, sig, nil
}
