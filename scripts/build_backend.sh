#!/usr/bin/env bash
# Build a production server with the same flags in Make, Docker, and releases.
# GOOS/GOARCH select the target; the output path is relative to the repository.
set -euo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
if [[ $# -ne 1 ]]; then
  echo "Usage: bash scripts/build_backend.sh OUTPUT" >&2
  exit 1
fi
version="${VERSION:-dev}"
commit="${COMMIT:-$(git rev-parse --short=12 HEAD 2>/dev/null || printf unknown)}"
build_time="${BUILD_TIME:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
mkdir -p "$(dirname "$1")"
CGO_ENABLED=0 go build -tags production -trimpath \
  -ldflags "-s -w -X main.buildVersion=$version -X main.buildCommit=$commit -X main.buildTime=$build_time" \
  -o "$1" ./cmd/server
