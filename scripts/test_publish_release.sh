#!/usr/bin/env bash
# Publishes fixture releases into a directory that stands in for the bucket.
set -Eeuo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
test_root="$(mktemp -d)"
trap 'rm -rf -- "$test_root"' EXIT
export FAKE_BUCKET="$test_root/bucket"
export RELEASE_BUCKET=releases RELEASE_S3_ENDPOINT=https://bucket.example.test
export AWS_ACCESS_KEY_ID=test AWS_SECRET_ACCESS_KEY=test
unset GITHUB_OUTPUT
mkdir -p "$FAKE_BUCKET" "$test_root/bin"

die() { printf 'error: %s\n' "$*" >&2; exit 1; }

# An object is FAKE_BUCKET/<key with / replaced>, with its headers beside it.
cat > "$test_root/bin/aws" <<'AWS'
#!/usr/bin/env bash
set -euo pipefail
[[ ! -f "$FAKE_BUCKET.down" ]] || { echo "service unavailable" >&2; exit 254; }
object() { printf '%s/%s' "$FAKE_BUCKET" "${1//\//%}"; }
option() { local name="$1"; shift; while (($#)); do [[ "$1" != "$name" ]] || { printf '%s' "$2"; return; }; shift; done; }
case "$1 $2" in
  "s3api put-object")
    [[ "$(option --key "$@")" != "${FAIL_PUT:-}" ]] || { echo "upload failed" >&2; exit 254; }
    target="$(object "$(option --key "$@")")"
    cp "$(option --body "$@")" "$target"
    jq -n --arg type "$(option --content-type "$@")" --arg cache "$(option --cache-control "$@")" \
      --arg metadata "$(option --metadata "$@")" '{type:$type,cache:$cache,sha256:($metadata|ltrimstr("sha256="))}' > "$target.headers"
    ;;
  "s3api list-objects-v2")
    prefix="$(option --prefix "$@")"
    for path in "$FAKE_BUCKET"/*; do
      name="${path##*/}"; name="${name//%//}"
      [[ "$name" == *.headers || "$name" != "$prefix"* ]] || jq -n --arg key "$name" '{Key:$key}'
    done | jq -s '{Contents:.}'
    ;;
  "s3api head-object") jq -r .sha256 "$(object "$(option --key "$@")").headers" ;;
  "s3api get-object") cp "$(object "$(option --key "$@")")" "${*: -1}" ;;
  *) echo "unexpected aws call: $*" >&2; exit 1 ;;
esac
AWS
chmod +x "$test_root/bin/aws"
export PATH="$test_root/bin:$PATH"

published() { cat "$FAKE_BUCKET/${1//\//%}"; }
header() { jq -r ".$2" "$FAKE_BUCKET/${1//\//%}.headers"; }
has_object() { [[ -f "$FAKE_BUCKET/${1//\//%}" ]]; }

add_blob() {
  local digest
  digest="$(sha256sum "$1" | awk '{print $1}')"
  cp "$1" "$layout/blobs/sha256/$digest"
  printf 'sha256:%s' "$digest"
}

# Builds a two-level image like buildx does: an index, a manifest, its config,
# and one layer. Sets image_digest.
make_image() {
  layout="$test_root/image-$1"
  mkdir -p "$layout/blobs/sha256"
  local file="$test_root/blob" config layer manifest
  printf '{"version":"%s"}' "$1" > "$file"; config="$(add_blob "$file")"
  printf 'layer of %s' "$1" > "$file"; layer="$(add_blob "$file")"
  jq -n --arg config "$config" --arg layer "$layer" '{schemaVersion:2,
    mediaType:"application/vnd.oci.image.manifest.v1+json",
    config:{digest:$config},layers:[{digest:$layer}]}' > "$file"
  manifest="$(add_blob "$file")"
  jq -n --arg manifest "$manifest" '{schemaVersion:2, mediaType:"application/vnd.oci.image.index.v1+json",
    manifests:[{digest:$manifest,mediaType:"application/vnd.oci.image.manifest.v1+json"}]}' > "$file"
  image_digest="$(add_blob "$file")"
  jq -n --arg digest "$image_digest" '{schemaVersion:2,
    manifests:[{digest:$digest,mediaType:"application/vnd.oci.image.index.v1+json"}]}' > "$layout/index.json"
}

make_release() {
  dist="$test_root/dist-$1"
  mkdir -p "$dist/deploy"
  make_image "$1"
  local name channel=stable
  [[ "$1" != *-* ]] || channel=beta
  for name in install.sh checksums.txt checksums.txt.sig checksums.txt.pem compatibility.json update.json.sig \
    walnutcms_linux_amd64.tar.gz walnutcms_linux_arm64.tar.gz walnutcms_deploy.tar.gz walnutcms-wp.cms-plugin.zip; do
    printf '%s of %s' "$name" "$1" > "$dist/$name"
  done
  jq -n --arg version "$1" --arg channel "$channel" --arg image "registry.example.test/walnutcms@$image_digest" \
    '{version:$version,channel:$channel,image:$image,published_at:"2027-01-01T00:00:00Z",
      release_notes_url:"https://example.test/\($version)"}' > "$dist/update.json"
}

publish() {
  make_release "$1"
  bash "$script_dir/publish_release_files.sh" "$dist" "$1" >/dev/null
  bash "$script_dir/publish_release_image.sh" "$layout" "$1" "$image_digest" >/dev/null
  bash "$script_dir/promote_release.sh" "$dist" "$1" >/dev/null
}

expect_state() {
  local step="$1" stable="$2" beta="$3" default="$4" found
  found="$(published v1/stable/update.json 2>/dev/null | jq -r .version || true)"
  [[ "$found" == "$stable" ]] || die "$step: the stable channel offers '$found', expected '$stable'"
  found="$(published v1/beta/update.json | jq -r .version)"
  [[ "$found" == "$beta" ]] || die "$step: the beta channel offers '$found', expected '$beta'"
  [[ "$(published install.sh)" == "install.sh of $default" ]] \
    || die "$step: the public installer is '$(published install.sh)', expected $default"
  cmp -s <(published "v2/walnutcms/manifests/latest") <(published "v2/walnutcms/manifests/$default") \
    || die "$step: the latest image is not $default"
  cmp -s <(published "v2/walnutcms/manifests/beta") <(published "v2/walnutcms/manifests/$beta") \
    || die "$step: the beta image is not $beta"
}

publish v1.0.0-beta.2
expect_state "first beta" "" v1.0.0-beta.2 v1.0.0-beta.2
publish v1.0.0-beta.10
expect_state "tenth beta" "" v1.0.0-beta.10 v1.0.0-beta.10
publish v1.0.0
expect_state "first stable" v1.0.0 v1.0.0 v1.0.0
publish v1.1.0-beta.1
expect_state "next beta" v1.0.0 v1.1.0-beta.1 v1.0.0
publish v1.0.1
expect_state "stable hotfix during a beta" v1.0.1 v1.1.0-beta.1 v1.0.1
publish v1.1.0
expect_state "second stable" v1.1.0 v1.1.0 v1.1.0
publish v1.0.2
expect_state "hotfix for an older line" v1.1.0 v1.1.0 v1.1.0

[[ "$(published v1/releases.json | jq -r '[.releases[].version] | join(" ")')" == \
  "v1.1.0 v1.1.0-beta.1 v1.0.2 v1.0.1 v1.0.0 v1.0.0-beta.10 v1.0.0-beta.2" ]] \
  || die "the release list is incomplete or out of order"

# The next release completes a promotion that stopped partway.
if (FAIL_PUT=v1/stable/update.json; export FAIL_PUT; publish v1.1.1) 2>/dev/null; then
  die "a failed promotion reported success"
fi
[[ "$(published v1/stable/update.json | jq -r .version)" == v1.1.0 ]] || die "the interrupted promotion was not simulated"
publish v1.2.0-beta.1
expect_state "beta after an interrupted stable release" v1.1.1 v1.2.0-beta.1 v1.1.1

# That includes the public installer.
if (FAIL_PUT=install.sh; export FAIL_PUT; publish v1.1.2) 2>/dev/null; then
  die "a promotion without its installer reported success"
fi
publish v1.2.0-beta.2
expect_state "beta after an interrupted installer" v1.1.2 v1.2.0-beta.2 v1.1.2

# An installer published on its own stays until the next recommended release.
bash "$script_dir/publish_installer.sh"
publish v1.2.0-beta.3
publish v1.1.2
cmp -s <(published install.sh) "$script_dir/install.sh" || die "a release replaced a later installer fix"
publish v1.1.3
expect_state "stable release after an installer fix" v1.1.3 v1.2.0-beta.3 v1.1.3

# The registry paths carry what container clients rely on.
[[ "$(header "v2/walnutcms/manifests/v1.1.0" type)" == application/vnd.oci.image.index.v1+json ]] \
  || die "the image index has the wrong content type"
[[ "$(header "v2/walnutcms/manifests/latest" cache)" == *no-store* ]] || die "a moving image tag is cacheable"
has_object v2/ || die "the registry does not answer /v2/"
while IFS= read -r digest; do
  has_object "v2/walnutcms/manifests/$digest" || die "a platform manifest was not uploaded"
  while IFS= read -r blob; do
    has_object "v2/walnutcms/blobs/$blob" || die "an image blob was not uploaded"
  done < <(published "v2/walnutcms/manifests/$digest" | jq -r '.config.digest, .layers[].digest')
done < <(published v2/walnutcms/manifests/v1.1.0 | jq -r '.manifests[].digest')
[[ "$(header releases/v1.1.0/walnutcms_linux_amd64.tar.gz cache)" == *immutable* ]] || die "release files must be cacheable forever"
has_object releases/v1.1.0/walnutcms-wp.cms-plugin.zip || die "a release file was not uploaded"

# A rerun is harmless, but a published release can never change.
publish v1.1.0
expect_state "rerun" v1.1.3 v1.2.0-beta.3 v1.1.3
printf 'changed' > "$dist/walnutcms_deploy.tar.gz"
if bash "$script_dir/publish_release_files.sh" "$dist" v1.1.0 >/dev/null 2>&1; then
  die "a published release file was replaced"
fi
[[ "$(published releases/v1.1.0/walnutcms_deploy.tar.gz)" == "walnutcms_deploy.tar.gz of v1.1.0" ]] \
  || die "a rejected upload still changed the release"

# An incomplete image is rejected before its tag appears.
make_release v1.2.0
rm -f -- "$layout"/blobs/sha256/"$(jq -r '.layers[0].digest' "$layout/blobs/sha256/$(jq -r '.manifests[0].digest' "$layout/blobs/${image_digest/://}" | cut -d: -f2)" | cut -d: -f2)"
if bash "$script_dir/publish_release_image.sh" "$layout" v1.2.0 >/dev/null 2>&1 || has_object v2/walnutcms/manifests/v1.2.0; then
  die "an incomplete image was published"
fi

# An outage must not be mistaken for an empty bucket.
touch "$FAKE_BUCKET.down"
for step in "publish_release_files.sh" "promote_release.sh"; do
  if bash "$script_dir/$step" "$dist" v1.2.0 >/dev/null 2>&1; then
    die "$step succeeded while the bucket was unreachable"
  fi
done
rm -f -- "$FAKE_BUCKET.down"
[[ "$(published v1/releases.json | jq '.releases | length')" == 13 ]] || die "an outage changed the release list"

if (unset RELEASE_BUCKET; bash "$script_dir/publish_release_files.sh" "$dist" v1.2.0) >/dev/null 2>&1; then
  die "publication continued without a configured bucket"
fi
for tag in v1.2 v1.2.0-nightly v1.2.0-beta v01.2.0; do
  if bash "$script_dir/publish_release_files.sh" "$dist" "$tag" >/dev/null 2>&1; then
    die "invalid release tag was accepted: $tag"
  fi
done
printf 'release publication tests passed\n'
