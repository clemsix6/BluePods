set quiet

export GOWORK := if path_exists(justfile_directory() / "../go.work") == "true" { justfile_directory() / "../go.work" } else { "off" }

# Build the folder a site copies next to its pages, in web/build
web: (_library "web/build" "")

# Build the library as the browser tests run it, in build/browsers
browsers-build: (_library "build/browsers" "browsertest")

# Test the library in real browsers, named by BROWSERS
browsers: browsers-build
    go test ./test/browser -count=1 -timeout 5m -v

_library out tags:
    #!/usr/bin/env bash
    set -euo pipefail
    mkdir -p "{{out}}"
    GOOS=js GOARCH=wasm go build -trimpath -tags "{{tags}}" -ldflags="-s -w" -o "{{out}}/bluepods.wasm" ./cmd/web
    cp web/*.js web/*.d.ts "{{out}}/"
    # The toolchain's files can be read-only: written through, so that a second build can.
    goroot=$(go env GOROOT)
    cat "$goroot/lib/wasm/wasm_exec.js" > "{{out}}/wasm_exec.js"
    version=$(head -n 1 "$goroot/VERSION")
    if ! grep -aqF "$version" "{{out}}/bluepods.wasm"; then
      echo "wasm_exec.js is that of $version, which did not build the program" >&2
      exit 1
    fi
