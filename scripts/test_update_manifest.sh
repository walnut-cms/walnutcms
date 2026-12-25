#!/usr/bin/env bash
set -Eeuo pipefail

# Disposable publication fixtures; no installed database or release is changed.
repo_root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
test_root="$(mktemp -d)"
trap 'rm -rf -- "$test_root"' EXIT
mkdir -p "$test_root/dist"
cd "$repo_root"
export WALNUTCMS_VERSION=v2.2.0
export WALNUTCMS_UPDATE_PRIVATE_KEY="$test_root/key.pem"
export WALNUTCMS_RELEASE_IMAGE="ghcr.io/example/cms@sha256:$(printf '%064d' 1)"
export WALNUTCMS_RELEASE_BINARY="$test_root/walnutcms"
go build -ldflags "-X main.buildVersion=v2.2.0 -X main.buildCommit=publication-test" -o "$WALNUTCMS_RELEASE_BINARY" ./cmd/server
openssl genpkey -algorithm ED25519 -out "$WALNUTCMS_UPDATE_PRIVATE_KEY"
for file in walnutcms_linux_amd64.tar.gz walnutcms_linux_arm64.tar.gz walnutcms_deploy.tar.gz walnutcms-2.2.0.tgz; do
  printf '%s' "publication fixture $file" > "$test_root/dist/$file"
done
bash scripts/build_update_manifest.sh "$test_root/dist"
openssl pkey -in "$WALNUTCMS_UPDATE_PRIVATE_KEY" -pubout -out "$test_root/public.pem"
base64 -d "$test_root/dist/update.json.sig" > "$test_root/signature"
openssl pkeyutl -verify -rawin -pubin -inkey "$test_root/public.pem" \
  -in "$test_root/dist/update.json" -sigfile "$test_root/signature"
jq -e '.channel=="stable" and .controller_protocol==1 and .minimum_postgres_major==14 and .artifacts.helm_chart.filename=="walnutcms-2.2.0.tgz"' "$test_root/dist/update.json" >/dev/null
digest="$(sha256sum "$test_root/dist/compatibility.json" | awk '{print $1}')"
jq -e --arg digest "$digest" '.artifacts.compatibility.sha256==$digest' "$test_root/dist/update.json" >/dev/null
jq -e '.source_version=="v2.2.0" and .source_build_commit=="publication-test" and
  (.migrations|length>0) and .migration_head==.migrations[-1].id and
  (has("certified_targets")|not) and (has("schema_fingerprints")|not)' "$test_root/dist/compatibility.json" >/dev/null

# Metadata from a binary built for another version must be rejected.
go build -ldflags "-X main.buildVersion=v2.1.0 -X main.buildCommit=publication-test" -o "$WALNUTCMS_RELEASE_BINARY" ./cmd/server
if bash scripts/build_update_manifest.sh "$test_root/dist" > "$test_root/rejected.log" 2>&1; then
  echo 'publication accepted metadata from another release binary' >&2; exit 1
fi
grep -q 'belongs to another version' "$test_root/rejected.log"

# A beta is signed for the beta channel, which the updater requires.
export WALNUTCMS_VERSION=v2.3.0-beta.1
go build -ldflags "-X main.buildVersion=v2.3.0-beta.1 -X main.buildCommit=publication-test" -o "$WALNUTCMS_RELEASE_BINARY" ./cmd/server
printf 'publication fixture chart' > "$test_root/dist/walnutcms-2.3.0-beta.1.tgz"
bash scripts/build_update_manifest.sh "$test_root/dist"
jq -e '.channel=="beta" and .version=="v2.3.0-beta.1" and .revoked_builds==[]' "$test_root/dist/update.json" >/dev/null

# Every release signs the committed list of revoked releases.
export WALNUTCMS_REVOKED_BUILDS_FILE=deploy/revoked-releases.json
bash scripts/build_update_manifest.sh "$test_root/dist"
jq -e --slurpfile revoked "$WALNUTCMS_REVOKED_BUILDS_FILE" '.revoked_builds==$revoked[0]' "$test_root/dist/update.json" >/dev/null
export WALNUTCMS_REVOKED_BUILDS_FILE="$test_root/revoked.json"
printf '[{"version":"v2.2.0","reason":"data loss"}]' > "$WALNUTCMS_REVOKED_BUILDS_FILE"
bash scripts/build_update_manifest.sh "$test_root/dist"
jq -e '.revoked_builds==[{version:"v2.2.0",reason:"data loss"}]' "$test_root/dist/update.json" >/dev/null
printf '[{"version":"2.2.0","reason":"data loss"}]' > "$WALNUTCMS_REVOKED_BUILDS_FILE"
if bash scripts/build_update_manifest.sh "$test_root/dist" >/dev/null 2>&1; then
  echo 'publication accepted a revocation that matches no release' >&2; exit 1
fi
printf '%s\n' 'signed update publication tests passed'
