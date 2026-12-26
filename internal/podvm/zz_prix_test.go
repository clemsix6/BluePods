package podvm

import (
	"context"
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

type prepared struct {
	r   wazero.Runtime
	c   wazero.CompiledModule
	in  []byte
	out []byte
}

func prepare(t *testing.T, path string, in []byte) *prepared {
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	p := &prepared{r: wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithMemoryLimitPages(256)), in: in}
	h := p.r.NewHostModuleBuilder("env")
	h.NewFunctionBuilder().WithGoFunction(api.GoFunc(func(_ context.Context, s []uint64) { s[0] = uint64(len(p.in)) }), nil, []api.ValueType{api.ValueTypeI32}).Export("input_len")
	h.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, m api.Module, s []uint64) { m.Memory().Write(uint32(s[0]), p.in) }), []api.ValueType{api.ValueTypeI32}, nil).Export("read_input")
	h.NewFunctionBuilder().WithGoModuleFunction(api.GoModuleFunc(func(_ context.Context, m api.Module, s []uint64) {
		v, _ := m.Memory().Read(uint32(s[0]), uint32(s[1]))
		p.out = append(p.out[:0], v...)
	}), []api.ValueType{api.ValueTypeI32, api.ValueTypeI32}, nil).Export("write_output")
	h.Instantiate(ctx)
	if p.c, err = p.r.CompileModule(ctx, b); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return p
}

// once runs the module in a new instance and returns the time of the instance, of the call, and the gas.
func (p *prepared) once(gas int64) (inst, call time.Duration, used int64, err error) {
	ctx := context.Background()
	start := time.Now()
	m, err := p.r.InstantiateModule(ctx, p.c, wazero.NewModuleConfig().WithName(""))
	if err != nil {
		return 0, 0, 0, err
	}
	g, _ := m.ExportedGlobal("b:gas").(api.MutableGlobal)
	if g != nil {
		g.Set(uint64(gas))
	}
	mid := time.Now()
	_, err = m.ExportedFunction("execute").Call(ctx)
	end := time.Now()
	if g != nil {
		used = gas - int64(g.Get())
	}
	m.Close(ctx)
	return mid.Sub(start), end.Sub(mid), used, err
}

func median(v []time.Duration) time.Duration {
	sort.Slice(v, func(i, j int) bool { return v[i] < v[j] })
	return v[len(v)/2]
}

func TestPrice(t *testing.T) {
	files, _ := filepath.Glob(os.Getenv("PASSE") + "/prix/*.wasm")
	for _, f := range files {
		name := strings.TrimSuffix(filepath.Base(f), ".wasm")
		if strings.HasPrefix(name, "instance") || name == "pile" {
			continue
		}
		n := uint32(64)
		p := prepare(t, f, binary.LittleEndian.AppendUint32(nil, n))
		if name == "croissance" {
			p.in = binary.LittleEndian.AppendUint32(nil, 255)
		} else {
			for {
				_, d, _, err := p.once(math.MaxInt64 / 2)
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				if d > 60*time.Millisecond || n > 1<<30 {
					break
				}
				n *= 2
				p.in = binary.LittleEndian.AppendUint32(nil, n)
			}
		}
		var v []time.Duration
		var used int64
		for i := 0; i < 7; i++ {
			_, d, u, err := p.once(math.MaxInt64 / 2)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			v, used = append(v, d), u
		}
		m := median(v)
		t.Logf("PRIX %s/%s %-22s %7.3f ns per paid instruction, %d paid in %v", runtime.GOOS, runtime.GOARCH, name, float64(m.Nanoseconds())/float64(used), used, m.Round(time.Microsecond))
		p.r.Close(context.Background())
	}
}

func TestPriceInstance(t *testing.T) {
	files, _ := filepath.Glob(os.Getenv("PASSE") + "/prix/instance*.wasm")
	for _, f := range files {
		p := prepare(t, f, nil)
		var v, w []time.Duration
		for i := 0; i < 301; i++ {
			a, b, _, err := p.once(1 << 40)
			if err != nil {
				t.Fatal(err)
			}
			v, w = append(v, a), append(w, b)
		}
		t.Logf("INSTANCE %s/%s %-20s instance %v, first call %v", runtime.GOOS, runtime.GOARCH, strings.TrimSuffix(filepath.Base(f), ".wasm"), median(v), median(w))
		p.r.Close(context.Background())
	}
}

func TestPriceStack(t *testing.T) {
	for _, depth := range []uint32{0, 10, 50, 100, 200, 400, 1000} {
		p := prepare(t, os.Getenv("PASSE")+"/prix/pile.wasm", binary.LittleEndian.AppendUint32(nil, depth))
		var v []time.Duration
		var used int64
		var err error
		for i := 0; i < 15; i++ {
			var d time.Duration
			_, d, used, err = p.once(math.MaxInt64 / 2)
			v = append(v, d)
		}
		e := ""
		if err != nil {
			e = strings.SplitN(err.Error(), "\n", 2)[0]
		}
		t.Logf("PILE %s/%s depth %d: %v, %d paid %s", runtime.GOOS, runtime.GOARCH, depth, median(v), used, e)
		p.r.Close(context.Background())
	}
}

func TestPriceOverhead(t *testing.T) {
	long := []byte(`{"player":"` + strings.Repeat("abcdefgh", 2000) + `","bet":12,"cards":[` + strings.Repeat("1,22,250,", 4000) + `3]}`)
	text := []byte(strings.Repeat("the quick brown fox 0123456789 ", 1500))
	key := make([]byte, 0, 8192)
	key = append(key, 0xd7, 0x5a, 0x98, 0x01, 0x82, 0xb1, 0x0a, 0xb7, 0xd5, 0x4b, 0xfe, 0xd3, 0xc9, 0x64, 0x07, 0x3a, 0x0e, 0xe1, 0x72, 0xf3, 0xda, 0xa6, 0x23, 0x25, 0xaf, 0x02, 0x1a, 0x68, 0xf7, 0x07, 0x51, 0x1a)
	key = append(key, make([]byte, 64)...)
	key[32] = 1
	key = append(key, text[:4000]...)
	for _, c := range []struct {
		name string
		in   []byte
	}{{"json_type", long}, {"json_libre", long}, {"std_json", long}, {"texte", text}, {"std_texte", text}, {"sha", text}, {"ed25519", key}, {"grands_nombres", text[:900]}, {"table_hachage", text}, {"u256", text[:32]}, {"decimal", []byte("12345.678901")}, {"expression", []byte("abcdefgh01")}} {
		var res [3]time.Duration
		var used int64
		for i, dir := range []string{"bruts", "sans_pile", "sortie"} {
			p := prepare(t, os.Getenv("PASSE")+"/"+dir+"/"+c.name+".wasm", c.in)
			var v []time.Duration
			for k := 0; k < 41; k++ {
				_, d, u, err := p.once(math.MaxInt64 / 2)
				if err != nil {
					t.Fatalf("%s: %v", c.name, err)
				}
				v, used = append(v, d), u
			}
			res[i] = median(v)
			p.r.Close(context.Background())
		}
		t.Logf("SURCOUT %s/%s %-15s raw %v, gas %v (%+.0f%%), gas and stack %v (%+.0f%%), %.2f ns per paid instruction", runtime.GOOS, runtime.GOARCH, c.name, res[0], res[1], 100*float64(res[1]-res[0])/float64(res[0]), res[2], 100*float64(res[2]-res[0])/float64(res[0]), float64(res[2].Nanoseconds())/float64(used))
	}
}
