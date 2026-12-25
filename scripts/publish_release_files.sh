#!/usr/bin/env bash
# Upload every file of a release to its permanent location in the bucket.
# Nothing points at the release until scripts/promote_release.sh runs.
set -Eeuo pipefail

dist_dir="${1:?usage: publish_release_files.sh DIST_DIR VERSION}"
version="${2:?usage: publish_release_files.sh DIST_DIR VERSION}"
# shellcheck source=scripts/release_lib.sh
source "$(dirname "${BASH_SOURCE[0]}")/release_lib.sh"
require_release_version "$version"
require_bucket_settings

# The installer and the updater cannot work without these.
for required in install.sh checksums.txt checksums.txt.sig checksums.txt.pem \
  walnutcms_linux_amd64.tar.gz walnutcms_linux_arm64.tar.gz walnutcms_deploy.tar.gz \
  compatibility.json update.json update.json.sig; do
  [[ -s "$dist_dir/$required" ]] || release_die "release file is missing: $required"
done
[[ "$(jq -r .version "$dist_dir/update.json")" == "$version" ]] \
  || release_die "update.json does not describe $version"

for path in "$dist_dir"/*; do
  [[ -f "$path" ]] || continue
  name="$(basename "$path")"
  upload_immutable "$path" "releases/$version/$name" "$(content_type_for "$name")"
done
printf 'Uploaded the files of %s\n' "$version"
