package fuzzguard

import (
	"fmt"
	"runtime"
	"testing"
	"time"
)

const (
	// baseBudget is what a decoder may allocate whatever the size of its input:
	// room for logging, builders and small fixed structures.
	baseBudget = 4 << 20

	// bytesPerInputByte is how much a decoder may allocate per byte it was given.
	// Decoding expands an input by a small factor; an allocation far above it
	// means a length or a count was believed before being checked.
	bytesPerInputByte = 256

	// maxDuration is far more than any decoder needs, even on a machine whose disk is
	// saturated: a decoder still running then walks a range or a count its input made
	// up.
	maxDuration = 30 * time.Second

	// stackSize is the room given to the goroutine dump of a stuck decoder.
	stackSize = 1 << 20
)

// Bounded runs decode over input and fails the test if it allocated out of
// proportion with the input, which is how a few bytes from outside exhaust a
// node's memory. A decoder that does not come back stops the process, since nothing
// can interrupt it. A panic is left to the fuzzing engine, which reports it with
// its input. decode may run twice, so it must not consume the input.
func Bounded(t *testing.T, input []byte, decode func()) {
	t.Helper()

	watchdog := time.AfterFunc(maxDuration, func() { stuck(len(input)) })
	defer watchdog.Stop()

	budget := uint64(baseBudget + bytesPerInputByte*len(input))

	spent := allocated(decode)
	if spent > budget {
		// The count covers the whole process, the fuzzing engine included. A decoder
		// that believes its input does so every time.
		spent = min(spent, allocated(decode))
	}
	if spent > budget {
		t.Fatalf("%d input bytes made the decoder allocate %d bytes (budget %d)", len(input), spent, budget)
	}
}

// allocated runs decode and returns the bytes the process allocated meanwhile.
func allocated(decode func()) uint64 {
	var before, after runtime.MemStats

	runtime.ReadMemStats(&before)
	decode()
	runtime.ReadMemStats(&after)

	return after.TotalAlloc - before.TotalAlloc
}

// stuck stops the process, showing where every goroutine is.
func stuck(inputSize int) {
	stacks := make([]byte, stackSize)
	stacks = stacks[:runtime.Stack(stacks, true)]

	panic(fmt.Sprintf("%d input bytes kept the decoder busy for more than %v\n%s", inputSize, maxDuration, stacks))
}
