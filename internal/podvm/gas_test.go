package podvm

import (
	"errors"
	"testing"
)

// TestGas_BudgetIsExact runs a call under the budget it needs, then under one unit
// less. Every node must stop a pod at the same instruction, so neither may move.
func TestGas_BudgetIsExact(t *testing.T) {
	pool, pod := loadSystemPod(t)
	input := buildSplitInput(1000, [32]byte{1}, 400, [32]byte{2})

	_, needed, err := pool.Execute(pod, input, 10_000_000)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}

	if output, used, err := pool.Execute(pod, input, needed); err != nil || used != needed || len(output) == 0 {
		t.Errorf("under the exact budget: used %d of %d, %d bytes out, error %v", used, needed, len(output), err)
	}
	if output, _, err := pool.Execute(pod, input, needed-1); !errors.Is(err, ErrGasExhausted) || output != nil {
		t.Errorf("one unit short: %d bytes out, error %v, want %v", len(output), err, ErrGasExhausted)
	}
}

// TestGas_MeteringAllocatesNothing compares two calls whose pods run different amounts
// of code. The pod reports its gas once per block of instructions, thousands of times a
// call, so a report that allocates costs more than the code it counts.
func TestGas_MeteringAllocatesNothing(t *testing.T) {
	pool, pod := loadSystemPod(t)

	measure := func(input []byte) (allocs float64, gas uint64) {
		allocs = testing.AllocsPerRun(20, func() {
			var err error
			if _, gas, err = pool.Execute(pod, input, 10_000_000); err != nil {
				t.Fatalf("execute: %v", err)
			}
		})
		return allocs, gas
	}

	short, shortGas := measure(buildMergeInput([]uint64{1, 2}, [32]byte{1}))
	long, longGas := measure(buildMergeInput(make([]uint64, 30), [32]byte{1}))
	if longGas < 2*shortGas {
		t.Fatalf("the calls take %d and %d gas, too close to compare", shortGas, longGas)
	}
	if long > short+10 {
		t.Errorf("%.0f allocations for %d gas and %.0f for %d: reporting gas allocates", short, shortGas, long, longGas)
	}
}
