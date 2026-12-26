package podvm

import (
	"context"
	"fmt"

	"github.com/tetratelabs/wazero/api"
)

const (
	// maxOutputSize is the largest result a pod may hand back, in bytes. It leaves room
	// for every object a transaction can name and bounds what a node copies and parses.
	maxOutputSize = 1 << 20

	// bytesPerGas is what a unit of gas copies between the node and a pod. It matches
	// what wasm-gas charges a pod for moving its own memory.
	bytesPerGas = 32
)

// execContext holds the execution state for a single WASM invocation.
type execContext struct {
	input        []byte     // input is the FlatBuffers-encoded PodExecuteInput
	output       []byte     // output is the FlatBuffers-encoded PodExecuteOutput
	memory       api.Memory // memory is the WASM linear memory
	gasLimit     uint64     // gasLimit is the maximum gas allowed
	gasUsed      uint64     // gasUsed tracks consumed gas
	gasExhausted bool       // gasExhausted is true if gas limit was exceeded
}

// buildHostModule creates the "env" module with host functions.
//
// A pod calls them as often as it likes for the price of a few instructions, and gas
// once per block of code. None goes through WithFunc, whose reflection on every call
// takes longer than the code the pod pays for.
func (p *Pool) buildHostModule(ctx context.Context, execCtx *execContext) (api.Module, error) {
	builder := p.runtime.NewHostModuleBuilder("env")

	export := func(name string, params, results int, call func(stack []uint64)) {
		i32s := []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}
		builder.NewFunctionBuilder().
			WithGoFunction(api.GoFunc(func(_ context.Context, stack []uint64) { call(stack) }), i32s[:params], i32s[:results]).
			Export(name)
	}

	export("gas", 1, 0, func(stack []uint64) { hostGas(execCtx, api.DecodeU32(stack[0])) })
	export("input_len", 0, 1, func(stack []uint64) { stack[0] = api.EncodeU32(hostInputLen(execCtx)) })
	export("read_input", 1, 0, func(stack []uint64) { hostReadInput(execCtx, api.DecodeU32(stack[0])) })
	export("write_output", 2, 0, func(stack []uint64) {
		hostWriteOutput(execCtx, api.DecodeU32(stack[0]), api.DecodeU32(stack[1]))
	})

	return builder.Instantiate(ctx)
}

// hostGas handles gas metering.
// Panics if gas limit is exceeded to abort execution.
func hostGas(execCtx *execContext, cost uint32) {
	execCtx.gasUsed += uint64(cost)

	if execCtx.gasUsed > execCtx.gasLimit {
		execCtx.gasExhausted = true
		panic("gas exhausted")
	}
}

// hostInputLen returns the length of the input buffer.
func hostInputLen(execCtx *execContext) uint32 {
	return uint32(len(execCtx.input))
}

// hostReadInput copies the input buffer into WASM memory at the given pointer. The pod
// pays for the size on every call.
func hostReadInput(execCtx *execContext, ptr uint32) {
	if execCtx.memory == nil || len(execCtx.input) == 0 {
		return
	}

	hostGas(execCtx, uint32(len(execCtx.input)/bytesPerGas))
	execCtx.memory.Write(ptr, execCtx.input)
}

// hostWriteOutput reads the output from WASM memory and stores it. The pod pays for the
// size on every call, and one past the limit aborts the execution.
func hostWriteOutput(execCtx *execContext, ptr, length uint32) {
	if execCtx.memory == nil || length == 0 {
		return
	}

	if length > maxOutputSize {
		panic(fmt.Sprintf("output of %d bytes, over the limit of %d", length, maxOutputSize))
	}
	hostGas(execCtx, length/bytesPerGas)

	data, ok := execCtx.memory.Read(ptr, length)
	if !ok {
		return
	}

	execCtx.output = make([]byte, length)
	copy(execCtx.output, data)
}
