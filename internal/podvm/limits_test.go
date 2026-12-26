package podvm

import (
	"bytes"
	"testing"
)

// Host functions of a hand-written pod, by the index its import section gives them.
const (
	readInput   = 0 // readInput is read_input(ptr)
	writeOutput = 1 // writeOutput is write_output(ptr, len)
)

// handWrittenPod encodes a module whose execute runs the given instructions over a
// memory of the given number of pages. It is not instrumented, so the only gas it uses
// is what the node charges it.
func handWrittenPod(pages uint32, code []byte) []byte {
	section := func(id byte, content ...byte) []byte {
		return append(append([]byte{id}, leb128(uint32(len(content)))...), content...)
	}
	name := func(s string) []byte { return append([]byte{byte(len(s))}, s...) }

	types := []byte{3, 0x60, 1, 0x7f, 0, 0x60, 2, 0x7f, 0x7f, 0, 0x60, 0, 0}
	imports := []byte{2}
	for i, function := range []string{"read_input", "write_output"} {
		imports = append(append(append(imports, name("env")...), name(function)...), 0, byte(i))
	}
	body := append(append([]byte{0}, code...), 0x0b)

	return bytes.Join([][]byte{
		{0, 'a', 's', 'm', 1, 0, 0, 0},
		section(1, types...),
		section(2, imports...),
		section(3, 1, 2),
		section(5, append([]byte{1, 0}, leb128(pages)...)...),
		section(7, append(append([]byte{1}, name("execute")...), 0, 2)...),
		section(10, append(append([]byte{1}, leb128(uint32(len(body)))...), body...)...),
	}, nil)
}

// callHost encodes a call of a host function with constant arguments.
func callHost(function byte, args ...uint32) []byte {
	var code []byte
	for _, arg := range args {
		code = append(append(code, 0x41), leb128(arg)...)
	}

	return append(code, 0x10, function)
}

// leb128 encodes a number below 2^31 in five bytes, which read the same signed or not.
func leb128(n uint32) []byte {
	return []byte{byte(n) | 0x80, byte(n>>7) | 0x80, byte(n>>14) | 0x80, byte(n>>21) | 0x80, byte(n >> 28)}
}

// TestHost_CopiesArePaidBySize reads the input twice and hands part of it back. A pod
// that loops over these calls costs the node the bytes, not the instructions.
func TestHost_CopiesArePaidBySize(t *testing.T) {
	pool := New()
	defer pool.Close()

	input := bytes.Repeat([]byte("pod"), 3200)
	const returned = 6400
	code := bytes.Join([][]byte{callHost(readInput, 0), callHost(readInput, 0), callHost(writeOutput, 0, returned)}, nil)

	pod, err := pool.Load(handWrittenPod(1, code), nil)
	if err != nil {
		t.Fatalf("load: %v", err)
	}

	want := uint64(2*len(input)+returned) / bytesPerGas
	output, gas, err := pool.Execute(pod, input, want)
	if err != nil || gas != want || !bytes.Equal(output, input[:returned]) {
		t.Errorf("%d gas, %d bytes out, error %v; want %d gas and %d bytes", gas, len(output), err, want, returned)
	}
	if output, _, err := pool.Execute(pod, input, want-1); err != ErrGasExhausted || output != nil {
		t.Errorf("one unit short: %d bytes out, error %v, want %v", len(output), err, ErrGasExhausted)
	}
}

// TestHost_OutputIsBounded hands back the largest output allowed, then one byte more.
func TestHost_OutputIsBounded(t *testing.T) {
	pool := New()
	defer pool.Close()

	for _, c := range []struct {
		size    uint32 // size is the output the pod hands back
		allowed bool   // allowed is whether the call succeeds
	}{{maxOutputSize, true}, {maxOutputSize + 1, false}, {1<<31 - 1, false}} {
		pod, err := pool.Load(handWrittenPod(32, callHost(writeOutput, 0, c.size)), nil)
		if err != nil {
			t.Fatalf("load: %v", err)
		}

		output, _, err := pool.Execute(pod, nil, 1<<40)
		if c.allowed && (err != nil || len(output) != int(c.size)) {
			t.Errorf("%d bytes: got %d and %v", c.size, len(output), err)
		}
		if !c.allowed && (err == nil || output != nil) {
			t.Errorf("%d bytes: accepted, %d bytes out", c.size, len(output))
		}
	}
}

// TestPool_MemoryIsBounded loads a pod that declares the most memory allowed, then one
// page more.
func TestPool_MemoryIsBounded(t *testing.T) {
	pool := New()
	defer pool.Close()

	if _, err := pool.Load(handWrittenPod(maxMemoryPages, nil), nil); err != nil {
		t.Errorf("a pod at the limit: %v", err)
	}
	if _, err := pool.Load(handWrittenPod(maxMemoryPages+1, nil), nil); err == nil {
		t.Error("a pod over the limit was loaded")
	}
}
