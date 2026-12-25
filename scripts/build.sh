#!/usr/bin/env bash
set -euo pipefail

repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"

if ! command -v go >/dev/null 2>&1; then
  echo "Go was not found on PATH" >&2
  exit 1
fi

mkdir -p build
(
  cd web
  pnpm build
)

VERSION="${VERSION:-dev}"
COMMIT="${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)}"
BUILD_TIME="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
export VERSION COMMIT BUILD_TIME

outputs=()
for arch in amd64 arm64; do
  output="build/walnutcms-linux-$arch"
  GOOS=linux GOARCH="$arch" bash scripts/build_backend.sh "$output"
  outputs+=("$output")
done

host_goos="$(go env GOOS)"
host_goarch="$(go env GOARCH)"
host_output="build/walnutcms-$host_goos-$host_goarch"
if [[ "$host_goos" == "windows" ]]; then
  host_output+=".exe"
fi
if [[ "$host_output" != "build/walnutcms-linux-amd64" && "$host_output" != "build/walnutcms-linux-arm64" ]]; then
  bash scripts/build_backend.sh "$host_output"
  outputs+=("$host_output")
fi

if command -v sha256sum >/dev/null 2>&1; then
  sha256sum "${outputs[@]}" > build/checksums.txt
fi
