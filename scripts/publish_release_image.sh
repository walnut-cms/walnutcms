#!/usr/bin/env bash
# Upload an OCI image layout to the bucket in the paths container clients
# request, which makes the bucket a read-only registry:
#
#   skopeo copy --all --preserve-digests docker://SOURCE oci:LAYOUT_DIR
#   publish_release_image.sh LAYOUT_DIR TAG [EXPECTED_DIGEST]
#
# Blobs go first and the tag last, so a visible tag is always complete.
set -Eeuo pipefail

layout="${1:?usage: publish_release_image.sh LAYOUT_DIR TAG [EXPECTED_DIGEST]}"
tag="${2:?usage: publish_release_image.sh LAYOUT_DIR TAG [EXPECTED_DIGEST]}"
expected_digest="${3:-}"
# shellcheck source=scripts/release_lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/release_lib.sh"
require_bucket_settings
[[ "$tag" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] || release_die "invalid image tag: $tag"

blob_path() {
  local path="$layout/blobs/${1/://}"
  [[ "$1" =~ ^sha256:[a-f0-9]{64}$ && -f "$path" ]] || release_die "image layout is missing $1"
  printf '%s' "$path"
}

# Upload a manifest after everything it references.
publish_manifest() {
  local digest="$1" media_type="$2" path listing entry
  local -a children blobs
  path="$(blob_path "$digest")"
  listing="$(jq -r '.manifests[]? | "\(.digest) \(.mediaType)"' "$path")"
  mapfile -t children <<<"$listing"
  listing="$(jq -r '[.config.digest?, .layers[]?.digest] | map(select(. != null)) | unique[]' "$path")"
  mapfile -t blobs <<<"$listing"
  for entry in "${children[@]}"; do
    [[ -z "$entry" ]] || publish_manifest "${entry%% *}" "${entry#* }"
  done
  for entry in "${blobs[@]}"; do
    [[ -n "$entry" ]] || continue
    listing="$(blob_path "$entry")"
    upload_immutable "$listing" "$IMAGE_PREFIX/blobs/$entry" application/octet-stream
  done
  upload_immutable "$path" "$IMAGE_PREFIX/manifests/$digest" "$media_type"
}

[[ "$(jq '.manifests | length' "$layout/index.json")" == 1 ]] || release_die "the image layout must hold exactly one image"
digest="$(jq -r '.manifests[0].digest' "$layout/index.json")"
media_type="$(jq -r '.manifests[0].mediaType' "$layout/index.json")"
[[ -z "$expected_digest" || "$digest" == "$expected_digest" ]] \
  || release_die "the image layout holds $digest, expected $expected_digest"

publish_manifest "$digest" "$media_type"
# Clients first ask whether /v2/ is a registry and expect a 200 response.
ping="$(mktemp)"
trap 'rm -f -- "$ping"' EXIT
printf '{}' > "$ping"
upload_object "$ping" v2/ application/json "$CACHE_BRIEFLY"
manifest="$(blob_path "$digest")"
upload_immutable "$manifest" "$IMAGE_PREFIX/manifests/$tag" "$media_type"
printf 'Uploaded image %s as %s\n' "$digest" "$tag"
