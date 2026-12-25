#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

dist_dir="${1:?usage: build_update_manifest.sh DIST_DIR}"
version="${WALNUTCMS_VERSION:?set WALNUTCMS_VERSION}"
base_url="${WALNUTCMS_UPDATE_BASE_URL:-https://updates.walnutcms.com}"
release_notes_url="${WALNUTCMS_UPDATE_RELEASE_NOTES_URL:-https://github.com/walnut-cms/walnutcms/releases/tag/$version}"
private_key="${WALNUTCMS_UPDATE_PRIVATE_KEY:?set WALNUTCMS_UPDATE_PRIVATE_KEY}"

# shellcheck source=scripts/release_lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/release_lib.sh"
require_release_version "$version"
command -v jq >/dev/null
command -v openssl >/dev/null
[[ -s "$private_key" ]] || { echo "the update signing private key is missing" >&2; exit 1; }

artifact_json() {
  local filename="$1" path size digest
  path="$dist_dir/$filename"
  [[ -f "$path" ]] || { echo "missing update artifact: $path" >&2; exit 1; }
  size="$(stat -c '%s' "$path")"
  digest="$(sha256sum "$path" | awk '{print $1}')"
  jq -n \
    --arg filename "$filename" \
    --arg url "$base_url/releases/$version/$filename" \
    --argjson size "$size" \
    --arg sha256 "$digest" \
    '{filename:$filename,url:$url,size:$size,sha256:$sha256}'
}

amd64="$(artifact_json walnutcms_linux_amd64.tar.gz)"
arm64="$(artifact_json walnutcms_linux_arm64.tar.gz)"
deploy="$(artifact_json walnutcms_deploy.tar.gz)"
chart="$(artifact_json "walnutcms-${version#v}.tgz")"
release_image="${WALNUTCMS_RELEASE_IMAGE:?set WALNUTCMS_RELEASE_IMAGE to the signed immutable image}"
[[ "$release_image" =~ @sha256:[a-f0-9]{64}$ ]] || { echo "release image must be immutable" >&2; exit 1; }
revocations='[]'
if [[ -n "${WALNUTCMS_REVOKED_BUILDS_FILE:-}" ]]; then
  revocations="$(jq -ce 'if type == "array" and all(.[]; (.version | type == "string" and startswith("v")) and (.reason | type == "string" and length > 0)) then . else error("invalid revocations") end' "$WALNUTCMS_REVOKED_BUILDS_FILE")"
fi
published_at="$(date -u +'%Y-%m-%dT%H:%M:%SZ')"

# The compatibility artifact is produced by the release binary itself: its
# embedded migrations with their compatibility reviews, registered data
# transformations, and compiled data capabilities. Rollback eligibility is
# computed from this metadata and each database's migration ledger.
release_binary="${WALNUTCMS_RELEASE_BINARY:?set WALNUTCMS_RELEASE_BINARY to a runnable build of this release}"
[[ -x "$release_binary" ]] || { echo "release binary is not executable: $release_binary" >&2; exit 1; }
"$release_binary" release metadata > "$dist_dir/compatibility.json"
jq -e --arg version "$version" '.source_version == $version and (.source_build_commit | length > 0)' \
  "$dist_dir/compatibility.json" >/dev/null || { echo "release binary metadata belongs to another version" >&2; exit 1; }
compatibility="$(artifact_json compatibility.json)"

jq -n \
  --arg version "$version" \
  --arg channel "$(release_channel "$version")" \
  --arg published_at "$published_at" \
  --arg release_notes_url "$release_notes_url" \
  --arg release_base_url "$base_url/releases/$version" \
  --arg image "$release_image" \
  --argjson revoked_builds "$revocations" \
  --argjson chart "$chart" \
  --argjson amd64 "$amd64" \
  --argjson arm64 "$arm64" \
  --argjson deploy "$deploy" \
  --argjson compatibility "$compatibility" \
  '{
    schema_version:1,
    channel:$channel,
    controller_protocol:1,
    minimum_postgres_major:14,
    revoked_builds:$revoked_builds,
    version:$version,
    image:$image,
    published_at:$published_at,
    release_notes_url:$release_notes_url,
    release_base_url:$release_base_url,
    database_backup_required:true,
    estimated_downtime_seconds:60,
    artifacts:{
      walnutcms_linux_amd64:$amd64,
      walnutcms_linux_arm64:$arm64,
      walnutcms_deploy:$deploy,
      compatibility:$compatibility,
      helm_chart:$chart
    }
  }' > "$dist_dir/update.json"

openssl pkeyutl -sign -rawin -inkey "$private_key" \
  -in "$dist_dir/update.json" -out "$dist_dir/update.json.sig.raw"
base64 -w0 "$dist_dir/update.json.sig.raw" > "$dist_dir/update.json.sig"
printf '\n' >> "$dist_dir/update.json.sig"
rm -f -- "$dist_dir/update.json.sig.raw"
