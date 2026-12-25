#!/usr/bin/env bash
# Replace the public installer without publishing a release.
set -Eeuo pipefail

script_dir="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=scripts/release_lib.sh
source "$script_dir/release_lib.sh"
require_bucket_settings
upload_object "$script_dir/install.sh" install.sh "$(content_type_for install.sh)" "$CACHE_BRIEFLY"
