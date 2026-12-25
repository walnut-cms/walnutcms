#!/usr/bin/env bash
# Make an uploaded release visible: list it, move the channel pointers and the
# moving image tags, and replace the public installer. All of them follow the
# whole release list, so a hotfix for an older line never takes installations
# backwards and any later run completes one that failed.
set -Eeuo pipefail

dist_dir="${1:?usage: promote_release.sh DIST_DIR VERSION}"
version="${2:?usage: promote_release.sh DIST_DIR VERSION}"
# shellcheck source=scripts/release_lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/release_lib.sh"
require_release_version "$version"
require_bucket_settings

work="$(mktemp -d)"
trap 'rm -rf -- "$work"' EXIT

index="$work/releases.json"
exists="$(object_exists v1/releases.json)" || release_die "could not read the release list"
if [[ "$exists" == true ]]; then
  bucket_api get-object --key v1/releases.json "$index" >/dev/null || release_die "could not read the release list"
else
  printf '{"schema_version":1,"releases":[]}\n' > "$index"
fi

# Semantic version precedence: a stable release sorts after its pre-releases,
# and alpha < beta < rc is alphabetical.
jq --slurpfile manifest "$dist_dir/update.json" --arg version "$version" '
  def precedence: capture("^v(?<major>\\d+)\\.(?<minor>\\d+)\\.(?<patch>\\d+)(-(?<stage>[a-z]+)\\.(?<number>\\d+))?$")
    | [(.major, .minor, .patch | tonumber), (.stage == null), (.stage // ""), (.number // "0" | tonumber)];
  $manifest[0] as $release
  | if $release.version != $version then error("update.json does not describe \($version)") else . end
  | .releases = ([.releases[] | select(.version != $version)] + [{
      version: $version, channel: $release.channel, published_at: $release.published_at,
      release_notes_url: $release.release_notes_url
    }] | sort_by(.version | precedence) | reverse)
' "$index" > "$work/next.json"
newest="$(jq -r '.releases[0].version' "$work/next.json")"
newest_stable="$(jq -r 'first(.releases[] | select(.channel == "stable") | .version) // ""' "$work/next.json")"
# Before the first stable release, the newest beta is what everyone installs.
recommended="${newest_stable:-$newest}"

# move_pointer CHANNEL VERSION
move_pointer() {
  printf '{"version":"%s"}\n' "$2" > "$work/pointer.json"
  upload_object "$work/pointer.json" "v1/$1/update.json" application/json "$CACHE_NEVER"
  printf 'The %s channel offers %s\n' "$1" "$2"
}

# promoted_version CHANNEL prints the version a channel offers now, if any.
promoted_version() {
  local exists
  exists="$(object_exists "v1/$1/update.json")" || release_die "could not check the $1 channel"
  [[ "$exists" == true ]] || return 0
  bucket_api get-object --key "v1/$1/update.json" "$work/promoted.json" >/dev/null \
    || release_die "could not read the $1 channel"
  jq -r .version "$work/promoted.json"
}

# move_image_tag TAG VERSION
move_image_tag() {
  local digest media_type
  bucket_api get-object --key "$IMAGE_PREFIX/manifests/$2" "$work/manifest" >/dev/null \
    || release_die "the image of $2 is not uploaded"
  bucket_api get-object --key "releases/$2/update.json" "$work/update.json" >/dev/null \
    || release_die "the files of $2 are not uploaded"
  digest="sha256:$(sha256sum "$work/manifest" | awk '{print $1}')"
  [[ "$(jq -r .image "$work/update.json")" == *"@$digest" ]] \
    || release_die "the uploaded image of $2 differs from its signed manifest"
  media_type="$(jq -r .mediaType "$work/manifest")"
  upload_object "$work/manifest" "$IMAGE_PREFIX/manifests/$1" "$media_type" "$CACHE_NEVER"
}

upload_object "$work/next.json" v1/releases.json application/json "$CACHE_NEVER"
move_image_tag latest "$recommended"
move_image_tag beta "$newest"
# The pointers move last, so a channel that already offers the recommended release
# has its installer. Leave that one alone: it may hold a later fix from the
# "Publish installer" workflow.
offered="$(promoted_version "$(release_channel "$recommended")")"
if [[ "$offered" != "$recommended" ]]; then
  bucket_api get-object --key "releases/$recommended/install.sh" "$work/install.sh" >/dev/null \
    || release_die "the installer of $recommended is not uploaded"
  upload_object "$work/install.sh" install.sh "$(content_type_for install.sh)" "$CACHE_BRIEFLY"
fi
move_pointer beta "$newest"
if [[ -n "$newest_stable" ]]; then
  move_pointer stable "$newest_stable"
fi
if [[ -n "${GITHUB_OUTPUT:-}" ]]; then
  printf 'recommended=%s\nnewest=%s\n' "$recommended" "$newest" >> "$GITHUB_OUTPUT"
fi
printf 'Published %s. Newest: %s. Installed by default: %s\n' "$version" "$newest" "$recommended"
