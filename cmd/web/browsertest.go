//go:build js && browsertest

// What the browser tests add to the program: work that lasts, on something the page made,
// while there is no node to talk to, and a way to end the program.

package main

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"syscall/js"
	"time"
)

// beforeChecks lets the worker handle what the page sends right after a sample, so that a
// test can end the program while this call is still waiting.
const beforeChecks = 50 * time.Millisecond

// sampleSigner is one key and its signature of the message of a sample.
type sampleSigner struct {
	key       ed25519.PublicKey // key is the public key of the signer
	signature []byte            // signature is what the signer made of the message
}

func init() {
	methods["verifySample"] = verifySample
	methods["crash"] = crash
}

// verifySample checks every signature of args.sample, args.times times in a row, and
// returns whether all are genuine.
func verifySample(args js.Value) (any, error) {
	times := args.Get("times").Int()
	if times < 1 {
		return nil, errors.New("times must be positive")
	}

	message, signers, err := decodeSample(args.Get("sample"))
	if err != nil {
		return nil, fmt.Errorf("read the sample:\n%w", err)
	}

	time.Sleep(beforeChecks)

	valid := true
	for range times {
		for _, signer := range signers {
			valid = ed25519.Verify(signer.key, message, signer.signature) && valid
		}
	}

	return valid, nil
}

// decodeSample reads the hexadecimal fields of a sample.
func decodeSample(sample js.Value) (message []byte, signers []sampleSigner, err error) {
	if message, err = hex.DecodeString(sample.Get("message").String()); err != nil {
		return nil, nil, fmt.Errorf("message:\n%w", err)
	}

	list := sample.Get("signers")
	if list.Length() == 0 {
		return nil, nil, errors.New("no signer")
	}

	for i := range list.Length() {
		signer, err := decodeSigner(list.Index(i))
		if err != nil {
			return nil, nil, fmt.Errorf("signer %d:\n%w", i, err)
		}

		signers = append(signers, signer)
	}

	return message, signers, nil
}

// decodeSigner reads one key and its signature.
func decodeSigner(value js.Value) (sampleSigner, error) {
	key, err := hex.DecodeString(value.Get("key").String())
	if err != nil {
		return sampleSigner{}, fmt.Errorf("key:\n%w", err)
	}

	if len(key) != ed25519.PublicKeySize {
		return sampleSigner{}, fmt.Errorf("a key of %d bytes", len(key))
	}

	signature, err := hex.DecodeString(value.Get("signature").String())
	if err != nil {
		return sampleSigner{}, fmt.Errorf("signature:\n%w", err)
	}

	return sampleSigner{key: key, signature: signature}, nil
}

// crash ends the program the way a bug would.
func crash(js.Value) (any, error) {
	panic("a test asked the program to crash")
}
