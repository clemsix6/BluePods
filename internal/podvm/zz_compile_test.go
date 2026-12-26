package podvm

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

func TestProbeCompile(t *testing.T) {
	files, _ := filepath.Glob(os.Getenv("PODS_DIR") + "/*.wasm")
	for _, f := range files {
		b, _ := os.ReadFile(f)
		ctx := context.Background()
		r := wazero.NewRuntimeWithConfig(ctx, wazero.NewRuntimeConfigCompiler().WithMemoryLimitPages(256).WithCoreFeatures(api.CoreFeaturesV2))
		println("MODULE", filepath.Base(f))
		runtime.GC()
		var a, z runtime.MemStats
		runtime.ReadMemStats(&a)
		start := time.Now()
		c, err := r.CompileModule(ctx, b)
		d := time.Since(start)
		if err != nil {
			t.Logf("%s: %v", filepath.Base(f), err)
			continue
		}
		runtime.ReadMemStats(&z)
		t.Logf("%s: %d bytes compiled in %v, %d MB allocated", filepath.Base(f), len(b), d.Round(100*time.Microsecond), (z.TotalAlloc-a.TotalAlloc)>>20)
		c.Close(ctx)
		r.Close(ctx)
	}
}
