#!/usr/bin/env bash
# Build nscli and nstui into build/, and keep a copy in releases/<version>-<git hash>/.
# GOOS and GOARCH build for another machine.   Use --out DIR to build only into DIR.
set -euo pipefail
cd "$(dirname "$0")/.."

version="$(git describe --tags --exact-match 2>/dev/null || git describe --tags --abbrev=0 2>/dev/null || echo v0.0.0)"
version="${version#v}"
hash="$(git rev-parse --short HEAD 2>/dev/null || echo nogit)"
[[ -z "$(git status --porcelain 2>/dev/null)" ]] || hash="$hash-dirty"
stamp="$version-$hash"
git describe --tags --exact-match >/dev/null 2>&1 && [[ "$hash" != *-dirty ]] && stamp="$version"

out=build
[[ "${1:-}" == "--out" ]] && out="$2"
ext=""
[[ "$(go env GOOS)" == windows ]] && ext=".exe"

export CGO_ENABLED=0
flags=(-trimpath -ldflags "-s -w -X github.com/hamwynp/nscli/internal/config.Version=$stamp")
mkdir -p "$out"
go build "${flags[@]}" -o "$out/nscli$ext" . &
one=$!
go build "${flags[@]}" -o "$out/nstui$ext" ./nstui
wait $one

if [[ "$out" == build ]]; then
  keep="releases/$version-$hash"
  mkdir -p "$keep"
  cp "$out/nscli$ext" "$out/nstui$ext" "$keep/"
  out="$keep"
fi
echo "Built: $out ($stamp)"
