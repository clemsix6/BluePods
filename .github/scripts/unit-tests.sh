#!/usr/bin/env bash
# Runs the unit tests, and fails when one of them skips itself: a test that did not run
# proves nothing, and go test reports it as a success.
set -euo pipefail

# Tests allowed to skip, one "package.Test" per line, each with its reason above it.
allowed=$(cat <<'LIST'
LIST
)

events=$(mktemp)
status=0
go test ./internal/... ./pkg/... ./cmd/... -race -count=1 -timeout 15m -json > "$events" || status=$?

# What go test prints without -json: one line per package, then what failed tests said.
jq -j 'select(.Action == "build-output" or (.Action == "output" and .Test == null)) | .Output' "$events"
jq -js '(map(select(.Action == "fail" and .Test) | .Package + "." + .Test) | unique) as $failed
  | .[] | select(.Action == "output" and .Test) | select(.Package + "." + .Test | IN($failed[])) | .Output' "$events"

skipped=$(jq -r 'select(.Action == "skip" and .Test) | .Package + "." + .Test' "$events" | grep -vxF "$allowed" || true)
if [ -n "$skipped" ]; then
  echo "::error::unit tests skipped themselves:"
  echo "$skipped"
  exit 1
fi

exit "$status"
