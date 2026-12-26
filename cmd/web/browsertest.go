//go:build js && browsertest

// What the browser tests add to the program: a way from the page to the pairing while
// there is no node to talk to, and a way to end the program.

package main

import (
	"encoding/hex"
	"errors"
	"fmt"
	"syscall/js"
	"time"

	"BluePods/internal/attest"
)

// beforeChecks lets the worker handle what the page sends right after a sample, so that a
// test can end the program while this call is still waiting.
const beforeChecks = 50 * time.Millisecond

func init() {
	methods["verifySample"] = verifySample
	methods["crash"] = crash
}

// verifySample checks the aggregate of one recorded vector, args.vector, args.times times in
// a row, and returns the verdict.
func verifySample(args js.Value) (any, error) {
	vector := args.Get("vector")
	times := args.Get("times").Int()

	if times < 1 {
		return nil, errors.New("times must be positive")
	}

	signature, message, keys, err := decodeSample(vector)
	if err != nil {
		return nil, fmt.Errorf("read the vector:\n%w", err)
	}

	time.Sleep(beforeChecks)

	valid := false
	for range times {
		valid = attest.VerifyAggregated(signature, message, keys)
	}

	return valid, nil
}

// decodeSample reads the hexadecimal fields of a vector.
func decodeSample(vector js.Value) (signature, message []byte, keys [][]byte, err error) {
	if signature, err = hex.DecodeString(vector.Get("signature").String()); err != nil {
		return nil, nil, nil, fmt.Errorf("signature:\n%w", err)
	}

	if message, err = hex.DecodeString(vector.Get("message").String()); err != nil {
		return nil, nil, nil, fmt.Errorf("message:\n%w", err)
	}

	list := vector.Get("keys")
	for i := range list.Length() {
		key, err := hex.DecodeString(list.Index(i).String())
		if err != nil {
			return nil, nil, nil, fmt.Errorf("key %d:\n%w", i, err)
		}

		keys = append(keys, key)
	}

	return signature, message, keys, nil
}

// crash ends the program the way a bug would.
func crash(js.Value) (any, error) {
	panic("a test asked the program to crash")
}
