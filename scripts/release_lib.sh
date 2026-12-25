# shellcheck shell=bash
# Shared by the release scripts: the version grammar and the release bucket.
# Source this file; it defines functions only.

# The bucket serves three hostnames with one layout:
#
#   install.sh                        installer (changes)
#   v1/<channel>/update.json          newest version of a channel (changes)
#   v1/releases.json                  every published version (changes)
#   releases/<version>/<file>         release files (never change)
#   v2/walnutcms/blobs/<digest>       container image layers (never change)
#   v2/walnutcms/manifests/<digest>   container image manifests (never change)
#   v2/walnutcms/manifests/<tag>      container image tags
readonly IMAGE_PREFIX="v2/walnutcms"
readonly CACHE_FOREVER="public,max-age=31536000,immutable"
readonly CACHE_NEVER="no-cache,no-store,must-revalidate"
readonly CACHE_BRIEFLY="public,max-age=300"

release_die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# The same grammar as internal/releaseversion/version.go.
require_release_version() {
  [[ "$1" =~ ^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-(alpha|beta|rc)\.(0|[1-9][0-9]*))?$ ]] \
    || release_die "release tags must be vMAJOR.MINOR.PATCH, optionally followed by -alpha.N, -beta.N or -rc.N: $1"
}

release_channel() {
  case "$1" in
    *-*) printf beta ;;
    *) printf stable ;;
  esac
}

require_bucket_settings() {
  local name
  for name in RELEASE_BUCKET RELEASE_S3_ENDPOINT AWS_ACCESS_KEY_ID AWS_SECRET_ACCESS_KEY; do
    [[ -n "${!name:-}" ]] || release_die "$name is not configured in the GitHub \"updates\" environment"
  done
  export AWS_DEFAULT_REGION="${AWS_DEFAULT_REGION:-auto}"
  # R2 does not implement every checksum newer AWS clients add by default.
  export AWS_REQUEST_CHECKSUM_CALCULATION=when_required
  export AWS_RESPONSE_CHECKSUM_VALIDATION=when_required
}

bucket_api() {
  aws s3api "$1" --endpoint-url "$RELEASE_S3_ENDPOINT" --bucket "$RELEASE_BUCKET" "${@:2}"
}

# Prints true or false. A failed request is an error rather than "missing", so
# an outage can never lead to overwriting a published object.
object_exists() {
  local listing
  listing="$(bucket_api list-objects-v2 --prefix "$1" --output json)" || return 1
  jq -r --arg key "$1" 'any(.Contents[]?; .Key == $key)' <<<"${listing:-"{}"}"
}

content_type_for() {
  case "$1" in
    *.json) printf application/json ;;
    *.tar.gz|*.tgz) printf application/gzip ;;
    *.zip) printf application/zip ;;
    *.sh) printf 'text/x-shellscript; charset=utf-8' ;;
    *) printf 'text/plain; charset=utf-8' ;;
  esac
}

# upload_object FILE KEY CONTENT_TYPE CACHE_CONTROL
# Uses put-object because `aws s3 cp` appends the file name to a key that ends
# in a slash, such as the registry's v2/.
upload_object() {
  local digest
  digest="$(sha256sum "$1" | awk '{print $1}')" || return 1
  bucket_api put-object --key "$2" --body "$1" --content-type "$3" --cache-control "$4" \
    --metadata "sha256=$digest" >/dev/null || release_die "could not upload $2"
}

# upload_immutable FILE KEY CONTENT_TYPE
# Skips an identical object and refuses to replace a different one, so a rerun
# finishes a partial upload without ever changing a published release.
upload_immutable() {
  local exists digest published
  exists="$(object_exists "$2")" || release_die "could not check whether $2 is already published"
  if [[ "$exists" == true ]]; then
    digest="$(sha256sum "$1" | awk '{print $1}')"
    published="$(bucket_api head-object --key "$2" --query Metadata.sha256 --output text)" \
      || release_die "could not read the published $2"
    [[ "$published" == "$digest" ]] || release_die "$2 is already published with different content"
    return
  fi
  upload_object "$1" "$2" "$3" "$CACHE_FOREVER"
}
