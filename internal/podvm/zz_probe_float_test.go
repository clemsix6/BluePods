package podvm

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"os"
	"runtime"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

func runFloat(t *testing.T, cfg wazero.RuntimeConfig, name string, n uint32) (string, time.Duration) {
	t.Helper()
	b, err := os.ReadFile(os.Getenv("PODS_DIR") + name + ".wasm")
	if err != nil {
		t.Skip(err)
	}
	ctx := context.Background()
	r := wazero.NewRuntimeWithConfig(ctx, cfg)
	defer r.Close(ctx)
	var out []byte
	h := r.NewHostModuleBuilder("env")
	h.NewFunctionBuilder().WithFunc(func(int64) {}).Export("gas")
	h.NewFunctionBuilder().WithFunc(func() uint32 { return 4 }).Export("input_len")
	h.NewFunctionBuilder().WithFunc(func(_ context.Context, m api.Module, p uint32) { m.Memory().WriteUint32Le(p, n) }).Export("read_input")
	h.NewFunctionBuilder().WithFunc(func(_ context.Context, m api.Module, p, l uint32) {
		v, _ := m.Memory().Read(p, l)
		out = append([]byte(nil), v...)
	}).Export("write_output")
	if _, err := h.Instantiate(ctx); err != nil {
		t.Fatal(err)
	}
	m, err := r.Instantiate(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if _, err := m.ExportedFunction("execute").Call(ctx); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(out), time.Since(start)
}

func TestProbeFloat(t *testing.T) {
	_ = binary.LittleEndian
	for _, name := range []string{"brut", "unique"} {
		c, _ := runFloat(t, wazero.NewRuntimeConfigCompiler(), name, 5_000_000)
		s, _ := runFloat(t, wazero.NewRuntimeConfigCompiler(), name, 200_000)
		i, _ := runFloat(t, wazero.NewRuntimeConfigInterpreter(), name, 200_000)
		t.Logf("%s/%s %s: compiler 5M %s, 200k %s, interpreter 200k %s", runtime.GOOS, runtime.GOARCH, name, c, s, i)
	}
	for _, name := range []string{"orbite_brut", "orbite_unique", "orbite_brut", "orbite_unique"} {
		o, d := runFloat(t, wazero.NewRuntimeConfigCompiler(), name, 20_000_000)
		t.Logf("%s/%s %s: %s, %.2f ns a turn", runtime.GOOS, runtime.GOARCH, name, o, float64(d.Nanoseconds())/20e6)
	}
}
