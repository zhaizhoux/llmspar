#!/usr/bin/env bash
set -euo pipefail

BIN="$(mktemp -d)/llmspar"
trap 'rm -rf "$(dirname "$BIN")"' EXIT

go build -o "$BIN" ./cmd/llmspar

echo "=== 1. Version ==="
"$BIN" version

echo "=== 2. Offline 3-Model SSE Arena Demo ==="
"$BIN" demo

echo "=== 3. Export Blind Arena HTML & JSON ==="
HTML_OUT="$(dirname "$BIN")/arena.html"
"$BIN" demo --format html --out "$HTML_OUT"
test -s "$HTML_OUT"
grep -q "Enable Blind Arena Mode" "$HTML_OUT"

"$BIN" demo --format json | grep -q '"offline-model-migration-arena"'

echo "LLMSPAR_SMOKE_PASS"
