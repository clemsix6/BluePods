package fuzzguard

import (
	"runtime"
	"testing"
)

const (
	// baseBudget is what a decoder may allocate whatever the size of its input:
	// room for logging, builders and small fixed structures.
	baseBudget = 4 << 20

	// bytesPerInputByte is how much a decoder may allocate per byte it was given.
	// Decoding expands an input by a small factor; an allocation far above it
	// means a length or a count was believed before being checked.
	bytesPerInputByte = 256
)

// Bounded runs decode over input and fails the test if it allocated out of
// proportion with the input, which is how a few bytes from outside exhaust a
// node's memory. A panic is left to the fuzzing engine, which reports it with its
// input.
func Bounded(t *testing.T, input []byte, decode func()) {
	t.Helper()

	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	decode()
	runtime.ReadMemStats(&after)

	budget := uint64(baseBudget + bytesPerInputByte*len(input))
	if spent := after.TotalAlloc - before.TotalAlloc; spent > budget {
		t.Fatalf("%d input bytes made the decoder allocate %d bytes (budget %d)", len(input), spent, budget)
	}
}
