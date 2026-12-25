#!/usr/bin/env bash
# Download an uploaded release through its public addresses, the way servers
# will, before anything points at it.
set -Eeuo pipefail

dist_dir="${1:?usage: verify_published_release.sh DIST_DIR VERSION}"
version="${2:?usage: verify_published_release.sh DIST_DIR VERSION}"
# shellcheck source=scripts/release_lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/release_lib.sh"
require_release_version "$version"

work="$(mktemp -d)"
trap 'rm -rf -- "${work:?}"' EXIT
base_url="$(jq -r .release_base_url "$dist_dir/update.json")"
image="$(jq -r .image "$dist_dir/update.json")"

for path in "$dist_dir"/*; do
  [[ -f "$path" ]] || continue
  name="$(basename "$path")"
  curl --proto '=https' --tlsv1.2 --fail --silent --show-error --retry 5 --retry-all-errors \
    --output "$work/download" "$base_url/$name" || release_die "$base_url/$name cannot be downloaded"
  cmp -s "$path" "$work/download" || release_die "$base_url/$name differs from the built file"
done

# Both platforms must pull, and the image must be the release it claims to be.
for platform in linux/arm64 linux/amd64; do
  docker pull --quiet --platform "$platform" "$image" || release_die "$image cannot be pulled for $platform"
done
reported="$(docker run --rm --platform linux/amd64 "$image" version)"
[[ "${reported%%$'\n'*}" == "WalnutCMS $version" ]] || release_die "$image reports: $reported"
# Recovery points copy the whole image with skopeo.
skopeo copy --all --preserve-digests "docker://$image" "oci-archive:$work/application.oci" \
  || release_die "$image cannot be copied by skopeo"
docker pull --quiet "${image%@*}:$version" || release_die "the $version image tag cannot be pulled"
printf 'Verified the public downloads of %s\n' "$version"
