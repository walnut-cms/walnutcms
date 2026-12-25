#!/usr/bin/env bash
# Package a built-in migration sidecar for every supported platform.
set -euo pipefail
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$repo_root"
case "${1:-}" in
  wp) name=wp-migrator; manifest=sidecars/wordpress/plugin.json ;;
  ghost) name=ghost-migrator; manifest=sidecars/ghost/plugin.json ;;
  *) echo "Usage: bash scripts/package_migrator.sh {wp|ghost}" >&2; exit 1 ;;
esac
out="$repo_root/build/$name-package"
# Only these two fixed build directories may be replaced.
case "$out" in
  "$repo_root/build/wp-migrator-package"|"$repo_root/build/ghost-migrator-package") ;;
  *) exit 1 ;;
esac
rm -rf -- "$out"
for target in linux-amd64 linux-arm64 windows-amd64 darwin-amd64 darwin-arm64; do
  os="${target%-*}"
  arch="${target#*-}"
  binary="$name"
  if [[ "$os" == windows ]]; then binary+=".exe"; fi
  mkdir -p "$out/bin/$target"
  CGO_ENABLED=0 GOOS="$os" GOARCH="$arch" go build -trimpath -o "$out/bin/$target/$binary" "./cmd/$name"
done
cp "$manifest" "$out/plugin.json"
archive="$repo_root/build/$name.cms-plugin.zip"
rm -f -- "$archive"
if command -v zip >/dev/null 2>&1; then
  (cd "$out" && zip -qr "$archive" plugin.json bin)
elif command -v python >/dev/null 2>&1; then
  (cd "$out" && python -m zipfile -c "$archive" plugin.json bin)
elif command -v python3 >/dev/null 2>&1; then
  (cd "$out" && python3 -m zipfile -c "$archive" plugin.json bin)
else
  echo "Packaging requires zip or Python 3" >&2
  exit 1
fi
echo "build/$name.cms-plugin.zip"
