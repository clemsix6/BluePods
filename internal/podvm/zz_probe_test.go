package podvm

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

const cap10k = 10_000 * 1000

func wasmDir() string {
	if d := os.Getenv("PODS_DIR"); d != "" {
		return d
	}
	return "testdata/probe/"
}

func load(t *testing.T, p *Pool, name string) [32]byte {
	t.Helper()
	b, err := os.ReadFile(wasmDir() + name + ".wasm")
	if err != nil {
		t.Skip(err)
	}
	start := time.Now()
	id, err := p.Load(b, nil)
	if err != nil {
		t.Fatalf("load %s: %v", name, err)
	}
	t.Logf("%s: %d bytes compiled in %v", name, len(b), time.Since(start))
	return id
}

func alloc() uint64 {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.TotalAlloc
}

func TestProbeNaN(t *testing.T) {
	p := New()
	defer p.Close()
	out, gas, err := p.Execute(load(t, p, "nan.gas"), nil, cap10k)
	t.Logf("%s/%s nan bits %s gas %d err %v", runtime.GOOS, runtime.GOARCH, hex.EncodeToString(out), gas, err)
}

func TestProbeDepth(t *testing.T) {
	for _, name := range []string{"depth.gas", "wide.gas"} {
		p := New()
		id := load(t, p, name)
		run := func(n uint32) (uint64, error) {
			_, gas, err := p.Execute(id, binary.LittleEndian.AppendUint32(nil, n), 1<<62)
			return gas, err
		}
		lo, hi := uint32(1), uint32(1<<25)
		for lo+1 < hi {
			mid := (lo + hi) / 2
			if _, err := run(mid); err == nil {
				lo = mid
			} else {
				hi = mid
			}
		}
		gas, _ := run(lo)
		before, start := alloc(), time.Now()
		_, err := run(hi)
		t.Logf("%s/%s %s: deepest %d, gas %d (cap %d), next fails after %v with %d MB allocated: %.90v", runtime.GOOS, runtime.GOARCH, name, lo, gas, cap10k, time.Since(start), (alloc()-before)>>20, err)
		p.Close()
	}
}

func TestProbeInterpreter(t *testing.T) {
	ctx := context.Background()
	b, err := os.ReadFile(wasmDir() + "depth.wasm")
	if err != nil {
		t.Skip(err)
	}
	r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigInterpreter())
	c, err := r.CompileModule(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []uint32{1900, 2100} {
		p := &Pool{runtime: r}
		_, _, err := p.executeModule(c, binary.LittleEndian.AppendUint32(nil, n), 1<<62)
		t.Logf("interpreter, depth %d: %.80v", n, err)
	}
}

func TestProbeFreeWork(t *testing.T) {
	for _, name := range []string{"empty.gas", "memory.gas", "table.gas"} {
		p := New()
		id := load(t, p, name)
		before, start := alloc(), time.Now()
		var gas uint64
		for range 20 {
			_, g, err := p.Execute(id, nil, cap10k)
			if err != nil {
				t.Fatal(err)
			}
			gas = g
		}
		t.Logf("%s: %v and %d KB per call for %d gas", name, time.Since(start)/20, (alloc()-before)/20>>10, gas)
		p.Close()
	}
}

func TestProbePricePerGas(t *testing.T) {
	for _, name := range []string{"busy.gas", "div.gas", "tight.gas", "locals.gas"} {
		p := New()
		id := load(t, p, name)
		start := time.Now()
		_, gas, err := p.Execute(id, nil, cap10k)
		d := time.Since(start)
		t.Logf("%s: %v for %d gas, %.2f ns per gas (%.40v)", name, d, gas, float64(d.Nanoseconds())/float64(gas), err)
		p.Close()
	}
}

func TestStuckNotMetered(t *testing.T) {
	for _, name := range []string{"tight", "start"} {
		p := New()
		id := load(t, p, name)
		done := make(chan error, 1)
		go func() { _, _, err := p.Execute(id, nil, 1); done <- err }()
		select {
		case err := <-done:
			t.Logf("%s, not metered, budget 1: ended %v", name, err)
		case <-time.After(3 * time.Second):
			t.Logf("%s, not metered, budget 1: still running after 3 s", name)
		}
	}
}

// 33 bytes of code section that declare n locals in one group.
func TestProbeDeclaredLocals(t *testing.T) {
	for _, n := range []uint32{1_000_000, 200_000_000, 2_000_000_000} {
		body := append([]byte{1}, binary.AppendUvarint(nil, uint64(n))...)
		body = append(body, 0x7e, 0x0b)
		code := append([]byte{1, byte(len(body))}, body...)
		m := []byte("\x00asm\x01\x00\x00\x00\x01\x04\x01\x60\x00\x00\x03\x02\x01\x00\x07\x0b\x01\x07execute\x00\x00")
		m = append(m, 10, byte(len(code)))
		m = append(m, code...)
		if n == 2_000_000_000 && os.Getenv("PROBE_BIG") == "" {
			continue
		}
		p := New()
		before, start := alloc(), time.Now()
		_, err := p.Load(m, nil)
		t.Logf("%d bytes declaring %d locals: %v, %d MB, %.100v", len(m), n, time.Since(start), (alloc()-before)>>20, err)
		p.Close()
	}
}

var _ = errors.Is
var _ api.Module

func TestProbeCompileTime(t *testing.T) {
	for _, name := range []string{"adds.gas", "branches.gas", "calls.gas"} {
		p := New()
		before := alloc()
		load(t, p, name)
		t.Logf("%s: %d MB allocated to compile", name, (alloc()-before)>>20)
		p.Close()
	}
}
