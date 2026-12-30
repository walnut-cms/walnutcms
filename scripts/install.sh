#!/usr/bin/env bash
set -Eeuo pipefail
umask 077

# Repository whose release workflow signs the published checksums.
readonly REPOSITORY="${WALNUTCMS_REPOSITORY:-walnut-cms/walnutcms}"
readonly INSTALLER_URL="https://get.walnutcms.com/install.sh"
readonly DOCKER_HELP_URL="https://docs.docker.com/engine/install/"
# Releases live at $UPDATE_URL/releases/<version>/, and the newest version of a
# channel is named by $UPDATE_URL/v1/<channel>/update.json. Mirrors keep the
# same layout.
readonly UPDATE_URL="${WALNUTCMS_UPDATE_URL:-https://updates.walnutcms.com}"
readonly DEFAULT_IMAGE="registry.walnutcms.com/walnutcms"
readonly INSTALL_DIR="${WALNUTCMS_INSTALL_DIR:-/opt/walnutcms}"
readonly CONFIG_DIR="${WALNUTCMS_CONFIG_DIR:-/etc/walnutcms}"
readonly STATE_DIR="${WALNUTCMS_STATE_DIR:-/var/lib/walnutcms}"
readonly BIN_PATH="/usr/local/bin/walnutcms"
readonly CONTROLLER_BIN_PATH="/usr/local/lib/walnutcms/controller"
readonly UPDATER_INSTALLER_PATH="/usr/local/lib/walnutcms/install.sh"
readonly INSTALL_LOCK_PATH="${WALNUTCMS_INSTALL_LOCK_PATH:-/run/lock/walnutcms-install.lock}"
readonly VERIFIED_RELEASE_DIR="${WALNUTCMS_VERIFIED_RELEASE_DIR:-}"
readonly MODE_FILE="${CONFIG_DIR}/install-mode"
readonly INSTALL_STATE_FILE="${CONFIG_DIR}/install-state"
readonly INSTALL_VERSION_FILE="${CONFIG_DIR}/install-version"
readonly INSTALL_PHASE_FILE="${CONFIG_DIR}/install-phase"
readonly INSTALL_DATABASE_MODE_FILE="${CONFIG_DIR}/install-database-mode"
readonly UPGRADE_VERSION_FILE="${CONFIG_DIR}/upgrade-version"
readonly UPGRADE_PHASE_FILE="${CONFIG_DIR}/upgrade-phase"
# Present when plugins were on at the time of an uninstall, so that a reinstall
# turns them on again.
readonly PLUGIN_SERVICES_FILE="${CONFIG_DIR}/plugin-services-enabled"
readonly NATIVE_PLUGIN_UNITS=(walnutcms-plugin-egress.service walnutcms-plugin-runner.service)
readonly COMPOSE_PLUGIN_PROFILE='profiles: \["plugins"\]'
readonly SWAP_FILE="${WALNUTCMS_SWAP_FILE:-/swapfile}"
readonly FSTAB_PATH="${WALNUTCMS_FSTAB_PATH:-/etc/fstab}"
readonly SWAP_FILE_MB=1024
# A little less than 1 GB and 2 GB, because the kernel keeps part of the memory
# that a provider advertises.
readonly MINIMUM_MEMORY_MB=900
readonly ENOUGH_MEMORY_MB=1800
readonly ENV_FILE="${CONFIG_DIR}/walnutcms.env"
readonly COMPOSE_WAIT_TIMEOUT_SECONDS=300
readonly NATIVE_READY_TIMEOUT_SECONDS=300

tmp_dir=""
checksum_manifest_verified=false
active_release_base=""
installer_lock_fd=""
answer=""
# BASH_SOURCE is unset here when the script is piped into bash. It then has no
# file name to suggest for running it again.
piped=false
self="$0"
if [[ -z "${BASH_SOURCE[0]:-}" ]]; then
  piped=true
  self="install.sh"
fi

log() { printf '\n==> %s\n' "$*"; }
warn() { printf 'warning: %s\n' "$*" >&2; }
die() { printf 'error: %s\n' "$*" >&2; exit 1; }
cleanup() {
  if [[ -n "$tmp_dir" && -d "$tmp_dir" ]]; then
    rm -rf -- "$tmp_dir"
  fi
  return 0
}
trap cleanup EXIT

usage() {
  cat <<'EOF'
Usage: install.sh [install|upgrade|repair|status|uninstall]
       install.sh plugins on|off          Start or stop the services that run sidecar plugins
       install.sh reset-password EMAIL    Print a one-time link that sets a new password

Environment overrides:
  WALNUTCMS_VERSION       Release to install or upgrade to (defaults to the newest)
  WALNUTCMS_CHANNEL       Release channel for the newest version: stable or beta
  WALNUTCMS_IMAGE         OCI image for Compose installations
  WALNUTCMS_UPDATE_URL    Release service or a mirror of it
  WALNUTCMS_VERIFIED_RELEASE_DIR  Root-owned artifacts pre-verified by the host updater
EOF
}

require_root() {
  [[ "$(id -u)" -eq 0 ]] || die "run this command as root (for example: sudo bash install.sh $*)"
  [[ "$(uname -s)" == "Linux" ]] || die "the installer supports Linux only"
}

require_command() { command -v "$1" >/dev/null 2>&1 || die "$1 is required"; }

acquire_install_lock() {
  local inherited_fd="${WALNUTCMS_INSTALL_LOCK_FD:-}"
  require_command flock
  if [[ -n "$inherited_fd" ]]; then
    [[ "$inherited_fd" =~ ^[0-9]+$ ]] \
      || die "the inherited installer lock descriptor is invalid"
    flock --exclusive --nonblock "$inherited_fd" \
      || die "the inherited installer lock is not held"
    installer_lock_fd="$inherited_fd"
    return
  fi
  exec {installer_lock_fd}>"$INSTALL_LOCK_PATH" \
    || die "could not open installer lock $INSTALL_LOCK_PATH"
  flock --exclusive "$installer_lock_fd" \
    || die "could not acquire installer lock $INSTALL_LOCK_PATH"
}

release_agent_maintenance() {
  if [[ "${WALNUTCMS_UPGRADE_INITIATOR:-}" != "update-agent" ]]; then
    return
  fi
  [[ "${WALNUTCMS_MAINTENANCE_HELD:-}" == "1" || "${WALNUTCMS_MAINTENANCE_HELD:-}" == "0" ]] \
    || die "the update agent did not confirm its maintenance state"
  local release_fd="${WALNUTCMS_MAINTENANCE_RELEASE_FD:-}"
  local acknowledge_fd="${WALNUTCMS_MAINTENANCE_ACK_FD:-}" acknowledgement
  [[ "$release_fd" =~ ^[0-9]+$ && "$acknowledge_fd" =~ ^[0-9]+$ ]] \
    || die "the update agent maintenance handoff descriptors are invalid"
  printf '.' >&"$release_fd" \
    || die "could not ask the update agent to release maintenance"
  IFS= read -r -N 1 -u "$acknowledge_fd" acknowledgement \
    || die "the update agent did not acknowledge released maintenance"
  [[ "$acknowledgement" == "." ]] \
    || die "the update agent sent an invalid maintenance acknowledgement"
}

detect_arch() {
  case "$(uname -m)" in
    x86_64|amd64) printf amd64 ;;
    aarch64|arm64) printf arm64 ;;
    *) die "unsupported CPU architecture: $(uname -m)" ;;
  esac
}

# With `curl ... | sudo bash`, standard input is this script, so questions go
# to the controlling terminal. Prints nothing when nobody can answer.
prompt_input() {
  if [[ -t 0 ]]; then
    printf /dev/stdin
  elif [[ "$piped" == true ]] && { : < /dev/tty; } 2>/dev/null; then
    printf /dev/tty
  fi
}

# Asks a question and leaves the reply in `answer`. Never call this inside
# $(...): when a piped installer reads the terminal, sudo-rs (Ubuntu's sudo)
# stops the installer and then resumes only the process it started. A subshell
# would wait forever.
prompt() {
  local message="$1" default_value="${2:-}" hint="${3:-${2:-}}" input
  input="$(prompt_input)"
  if [[ -z "$input" ]]; then
    [[ -n "$default_value" ]] || die "interactive input is required for: $message"
    answer="$default_value"
    return
  fi
  read -r -p "$message${hint:+ [$hint]}: " answer < "$input" || answer_unreadable
  answer="${answer:-$default_value}"
}

prompt_secret() {
  local message="$1" input
  input="$(prompt_input)"
  [[ -n "$input" ]] || die "interactive input is required for: $message"
  read -r -s -p "$message: " answer < "$input" || answer_unreadable
  printf '\n' >&2
  [[ "$answer" != *$'\n'* && "$answer" != *$'\r'* ]] || die "$message contains a newline"
}

answer_unreadable() {
  printf '\n' >&2
  die "could not read an answer from the terminal; download the installer and run it again: curl -fsSLO $INSTALLER_URL && sudo bash install.sh"
}

# Asks until the reply is one of the options, by first letter or whole word, and
# leaves that option in `answer`. An empty reply selects the default.
choose() {
  local message="$1" default_option="$2" option letter hint="" help=""
  shift 2
  for option in "$@"; do
    letter="${option:0:1}"
    help+="${help:+ or }$letter for $option"
    [[ "$option" != "$default_option" ]] || letter="${letter^^}"
    hint+="${hint:+/}$letter"
  done
  while true; do
    prompt "$message" "$default_option" "$hint"
    for option in "$@"; do
      if [[ "${answer,,}" == "$option" || "${answer,,}" == "${option:0:1}" ]]; then
        answer="$option"
        return
      fi
    done
    warn "enter $help"
  done
}

confirm() {
  choose "$1" "${2:-no}" yes no
  [[ "$answer" == yes ]]
}

# Reads a value of /proc/meminfo in megabytes.
meminfo_mb() {
  awk -v key="$1:" '$1 == key { printf "%d", $2 / 1024 }' /proc/meminfo
}

# The memory limit of the API or the worker on this server, in megabytes: a
# share of it, but enough to start.
process_memory_mb() {
  local total share minimum
  case "$1" in
    api) share=25 minimum=192 ;;
    worker) share=60 minimum=256 ;;
  esac
  total="$(meminfo_mb MemTotal)"
  [[ "$total" =~ ^[0-9]+$ && "$total" -gt 0 ]] || return 1
  total=$((total * share / 100))
  printf '%d' "$((total > minimum ? total : minimum))"
}

# A server with little memory and no swap has nowhere to go during a peak:
# Linux ends a process, often the database.
prepare_server_memory() {
  local memory free_mb
  memory="$(meminfo_mb MemTotal)"
  [[ "$memory" =~ ^[0-9]+$ && "$memory" -gt 0 ]] || return 0
  if ((memory < MINIMUM_MEMORY_MB)); then
    warn "this server has $memory MB of memory; WalnutCMS needs at least 1 GB to run reliably"
  fi
  ((memory < ENOUGH_MEMORY_MB)) && [[ "$(meminfo_mb SwapTotal)" == 0 ]] || return 0
  if [[ -e "$SWAP_FILE" ]]; then
    warn "this server has $memory MB of memory and no active swap; $SWAP_FILE exists and was left alone"
    return 0
  fi
  free_mb="$(df -Pm "$(dirname "$SWAP_FILE")" 2>/dev/null | awk 'NR == 2 { print $4 }')"
  if [[ ! "$free_mb" =~ ^[0-9]+$ ]] || ((free_mb < SWAP_FILE_MB + 3072)); then
    warn "this server has $memory MB of memory and no swap, and too little free disk space for a swap file"
    return 0
  fi
  if [[ -z "$(prompt_input)" ]]; then
    warn "this server has $memory MB of memory and no swap; run this command in a terminal to add a swap file"
    return 0
  fi
  confirm "This server has $memory MB of memory and no swap. Add a 1 GB swap file, so that it survives short peaks" yes \
    || return 0
  if create_swap_file; then
    log "Added a 1 GB swap file at $SWAP_FILE"
  else
    warn "this server does not allow a swap file; WalnutCMS continues without one"
  fi
}

create_swap_file() {
  if dd if=/dev/zero of="$SWAP_FILE" bs=1M count="$SWAP_FILE_MB" status=none \
    && chmod 0600 "$SWAP_FILE" \
    && mkswap "$SWAP_FILE" >/dev/null \
    && swapon "$SWAP_FILE" 2>/dev/null; then
    # The entry of a swap file that was deleted works for the new one.
    if grep -qs "^${SWAP_FILE}[[:space:]]" "$FSTAB_PATH" \
      || printf '\n%s none swap sw 0 0\n' "$SWAP_FILE" >> "$FSTAB_PATH"; then
      return 0
    fi
    swapoff "$SWAP_FILE"
  fi
  rm -f -- "$SWAP_FILE"
  return 1
}

random_hex() {
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex 32
  else
    od -An -N32 -tx1 /dev/urandom | tr -d ' \n'
  fi
}

download() {
  local url="$1" output="$2"
  curl --proto '=https' --tlsv1.2 --fail --location --silent --show-error \
    --retry 3 --retry-connrefused --output "$output" "$url"
}

fetch_verified() {
  local artifact="$1" destination="$2" checksum_file="$tmp_dir/checksums.txt" expected
  if [[ -n "$VERIFIED_RELEASE_DIR" ]]; then
    validate_verified_release_dir
    cp -- "$VERIFIED_RELEASE_DIR/checksums.txt" "$checksum_file" \
      || die "could not read the updater-verified checksum handoff"
  fi
  if [[ ! -f "$checksum_file" ]]; then
	download "$active_release_base/checksums.txt" "$checksum_file"
	verify_checksum_manifest "$checksum_file"
  fi
  if [[ -n "$VERIFIED_RELEASE_DIR" ]]; then
    cp -- "$VERIFIED_RELEASE_DIR/$artifact" "$destination" \
      || die "updater-verified artifact was not found: $artifact"
  else
    download "$active_release_base/$artifact" "$destination"
  fi
  expected="$(awk -v name="$artifact" '$2 == name || $2 == "*" name {print $1}' "$checksum_file")"
  [[ "$expected" =~ ^[a-fA-F0-9]{64}$ ]] || die "release checksum for $artifact was not found"
  printf '%s  %s\n' "$expected" "$destination" | sha256sum --check --status \
    || die "checksum verification failed for $artifact"
}

validate_verified_release_dir() {
  local owner mode
  [[ "$VERIFIED_RELEASE_DIR" == /* && -d "$VERIFIED_RELEASE_DIR" ]] \
    || die "WALNUTCMS_VERIFIED_RELEASE_DIR must be an absolute directory"
  owner="$(stat -c '%u' "$VERIFIED_RELEASE_DIR")"
  mode="$(stat -c '%a' "$VERIFIED_RELEASE_DIR")"
  [[ "$owner" == 0 ]] || die "the verified release directory must be owned by root"
  (( (8#$mode & 8#022) == 0 )) \
    || die "the verified release directory must not be writable by group or other users"
  [[ -f "$VERIFIED_RELEASE_DIR/checksums.txt" ]] \
    || die "the verified release directory is missing checksums.txt"
}

verify_checksum_manifest() {
  local checksum_file="$1" signature="$tmp_dir/checksums.txt.sig" certificate="$tmp_dir/checksums.txt.pem"
  [[ "$checksum_manifest_verified" == false ]] || return
  if ! command -v cosign >/dev/null 2>&1; then
	warn "cosign is not installed; release authenticity relies on HTTPS and SHA-256 checksums"
	warn "install cosign to enforce the release workflow's keyless signature"
	checksum_manifest_verified=true
	return
  fi
  download "$active_release_base/checksums.txt.sig" "$signature"
  download "$active_release_base/checksums.txt.pem" "$certificate"
  cosign verify-blob "$checksum_file" \
	--signature "$signature" \
	--certificate "$certificate" \
	--certificate-identity-regexp "^https://github.com/${REPOSITORY}/.github/workflows/release.yml@refs/tags/v.*$" \
	--certificate-oidc-issuer "https://token.actions.githubusercontent.com" >/dev/null \
	|| die "release signature verification failed"
  checksum_manifest_verified=true
}

write_env_value() {
  local key="$1" value="$2" escaped
  [[ "$value" != *$'\n'* && "$value" != *$'\r'* ]] || die "$key contains a newline"
  escaped="${value//\\/\\\\}"
  escaped="${escaped//\"/\\\"}"
  printf '%s="%s"\n' "$key" "$escaped"
}

write_compose_env_value() {
  local key="$1" value="$2" escaped
  [[ "$value" != *$'\n'* && "$value" != *$'\r'* ]] || die "$key contains a newline"
  escaped="${value//\\/\\\\}"
  escaped="${escaped//\'/\\\'}"
  printf "%s='%s'\n" "$key" "$escaped"
}

validate_compose_version() {
  local version="$1"
  [[ "$version" =~ ^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$ ]] \
    || die "invalid WalnutCMS image tag: $version"
}

# Prints the newest version of a channel, or nothing when the channel has no
# release yet. Any other failure is an error, so an outage never looks like a
# missing stable release.
newest_channel_version() {
  local url="${UPDATE_URL%/}/v1/$1/update.json" response status
  response="$(curl --proto '=https' --tlsv1.2 --location --silent --show-error \
    --retry 3 --retry-connrefused --write-out '\n%{http_code}' "$url")" || return 1
  status="${response##*$'\n'}"
  case "$status" in
    200) ;;
    404) return 0 ;;
    *) return 1 ;;
  esac
  [[ "${response%$'\n'*}" =~ \"version\"[[:space:]]*:[[:space:]]*\"([^\"]+)\" ]] || return 1
  # The stable channel never offers a pre-release.
  [[ "$1" != stable || "${BASH_REMATCH[1]}" != *-* ]] || return 1
  printf '%s' "${BASH_REMATCH[1]}"
}

# Prints a key that sorts release versions, with a stable release after its
# pre-releases. Fails for any other image tag.
release_sort_key() {
  local stage=4
  [[ "$1" =~ ^v([0-9]+)\.([0-9]+)\.([0-9]+)(-(alpha|beta|rc)\.([0-9]+))?$ ]] || return 1
  case "${BASH_REMATCH[5]:-}" in
    alpha) stage=1 ;;
    beta) stage=2 ;;
    rc) stage=3 ;;
  esac
  printf '%09d%09d%09d%d%09d' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" \
    "$stage" "${BASH_REMATCH[6]:-0}"
}

release_older_than() {
  local left right
  left="$(release_sort_key "$1")" && right="$(release_sort_key "$2")" || return 1
  [[ "$left" < "$right" ]]
}

# Resolves the release to install. Upgrades pass the installed version: a beta
# installation keeps following the beta channel, whose newest release may be a
# stable one. Only an explicit WALNUTCMS_VERSION can select an older release.
resolve_compose_version() {
  local requested="${WALNUTCMS_VERSION:-}" installed="${1:-}" channel="${WALNUTCMS_CHANNEL:-}" version
  channel="${channel,,}"
  [[ ! "$requested" =~ ^[0-9]+\.[0-9]+\.[0-9]+ ]] || requested="v$requested"
  if [[ -z "$channel" ]]; then
    channel=stable
    [[ "$installed" != *-* ]] || channel=beta
  fi
  if [[ -n "$requested" && "$requested" != "latest" ]]; then
    validate_compose_version "$requested"
    printf '%s' "$requested"
    return
  fi
  case "$channel" in
    stable|beta) ;;
    *) die "WALNUTCMS_CHANNEL must be stable or beta" ;;
  esac
  version="$(newest_channel_version "$channel")" \
    || die "could not read the newest $channel release from $UPDATE_URL"
  if [[ -z "$version" && "$channel" == stable && -z "$installed" ]]; then
    warn "no stable release is published yet; using the newest beta"
    version="$(newest_channel_version beta)" \
      || die "could not read the newest beta release from $UPDATE_URL"
  fi
  [[ -n "$version" ]] || die "no $channel release is published at $UPDATE_URL"
  validate_compose_version "$version"
  if release_older_than "$version" "$installed"; then
    die "the installed $installed is newer than the newest $channel release, $version"
  fi
  printf '%s' "$version"
}

select_release_base() {
  validate_compose_version "$1"
  active_release_base="${UPDATE_URL%/}/releases/$1"
  checksum_manifest_verified=false
}

# Records the release that Compose runs. The updater follows it again: only a
# rollback from the dashboard keeps the updater on another release.
persist_compose_version() {
  local version="$1" env_path="$INSTALL_DIR/.env" temporary
  [[ -f "$env_path" ]] || die "Compose environment file was not found: $env_path"
  validate_compose_version "$version"
  temporary="$(mktemp "$INSTALL_DIR/.env.tmp.XXXXXXXX")"
  if ! awk 'index($0, "WALNUTCMS_VERSION=") != 1 && index($0, "WALNUTCMS_UPDATER_VERSION=") != 1' \
    "$env_path" > "$temporary"; then
    rm -f -- "$temporary"
    die "could not update the Compose environment file"
  fi
  write_compose_env_value WALNUTCMS_VERSION "$version" >> "$temporary"
  chmod 0600 "$temporary"
  mv -f -- "$temporary" "$env_path"
}

persist_private_value() {
  local path="$1" value="$2" temporary
  install -d -m 0750 "$(dirname "$path")" \
    || die "could not create the checkpoint directory for $path"
  temporary="$(mktemp "${path}.tmp.XXXXXXXX")" \
    || die "could not create a temporary checkpoint for $path"
  printf '%s\n' "$value" > "$temporary" \
    || die "could not write the temporary checkpoint for $path"
  chmod 0600 "$temporary" \
    || die "could not protect the temporary checkpoint for $path"
  mv -f -- "$temporary" "$path" \
    || die "could not commit the checkpoint at $path"
}

read_private_value() {
  local path="$1"
  [[ -f "$path" ]] || return 1
  tr -d '[:space:]' < "$path"
}

read_compose_env_value() {
  local key="$1" line value
  line="$(grep -E "^${key}=" "$INSTALL_DIR/.env" | tail -n1 || true)"
  [[ -n "$line" ]] || return 1
  value="${line#*=}"
  if [[ "$value" == \'*\' ]]; then
    value="${value#\'}"
    value="${value%\'}"
    value="${value//\\\'/\'}"
  elif [[ "$value" == \"*\" ]]; then
    value="${value#\"}"
    value="${value%\"}"
    value="${value//\\\"/\"}"
    value="${value//\\\\/\\}"
  fi
  printf '%s' "$value"
}

persist_install_phase() {
  persist_private_value "$INSTALL_PHASE_FILE" "$1"
}

install_phase_rank() {
  case "$1" in
    configured) printf 10 ;;
    database-ready) printf 20 ;;
    artifacts-ready) printf 30 ;;
    services-stopped) printf 40 ;;
    runtime-ready) printf 50 ;;
    proxy-ready) printf 60 ;;
    migrated) printf 70 ;;
    services-started) printf 80 ;;
    complete) printf 90 ;;
    *) return 1 ;;
  esac
}

install_phase_before() {
  local current="$1" target="$2" current_rank target_rank
  current_rank="$(install_phase_rank "$current")" || die "unknown install checkpoint: ${current:-missing}"
  target_rank="$(install_phase_rank "$target")" || die "unknown target install checkpoint: $target"
  ((current_rank < target_rank))
}

detect_install_phase() {
  local phase state
  phase="$(read_private_value "$INSTALL_PHASE_FILE" || true)"
  state="$(detect_install_state || true)"
  if [[ -n "$phase" ]]; then
    install_phase_rank "$phase" >/dev/null || die "unknown install checkpoint: $phase"
    if [[ "$state" == incomplete && "$phase" == complete ]]; then
      # Cancellation can land after the token phase is checkpointed but before
      # install-state becomes awaiting-claim. Repeat only token issuance so a
      # token lost with the interrupted output is rotated safely on resume.
      phase=services-started
      persist_install_phase "$phase"
    fi
    printf '%s' "$phase"
    return
  fi
  case "$state" in
    awaiting-claim) phase=complete ;;
    incomplete|uninstalled) phase=configured ;;
    *) phase=configured ;;
  esac
  persist_install_phase "$phase"
  printf '%s' "$phase"
}

selected_install_version() {
  local mode="$1" recorded version=""
  recorded="$(read_private_value "$INSTALL_VERSION_FILE" || true)"
  # Updates from the dashboard change the release in .env, not the checkpoint.
  if [[ "$mode" == compose ]]; then
    version="$(read_compose_env_value WALNUTCMS_VERSION || true)"
  fi
  version="${version:-$recorded}"
  if [[ -z "$version" && "$mode" == native ]]; then
    if [[ -x "$BIN_PATH" ]]; then
      version="$(installed_native_version)"
    elif [[ -n "${WALNUTCMS_VERSION:-}" ]]; then
      version="$(resolve_compose_version)"
    fi
  fi
  [[ -n "$version" ]] \
    || die "cannot determine the release selected by the interrupted $mode install; rerun with WALNUTCMS_VERSION set to that original release"
  validate_compose_version "$version"
  [[ "$version" == "$recorded" ]] || persist_private_value "$INSTALL_VERSION_FILE" "$version"
  printf '%s' "$version"
}

initial_install_version() {
  local version
  version="$(read_private_value "$INSTALL_VERSION_FILE" || true)"
  if [[ -z "$version" ]]; then
    version="$(resolve_compose_version)"
    validate_compose_version "$version"
    persist_private_value "$INSTALL_VERSION_FILE" "$version"
  fi
  validate_compose_version "$version"
  printf '%s' "$version"
}

selected_upgrade_version() {
  local mode="$1" version installed
  version="$(read_private_value "$UPGRADE_VERSION_FILE" || true)"
  if [[ -z "$version" ]]; then
    [[ ! -f "$UPGRADE_PHASE_FILE" ]] \
      || die "upgrade checkpoint exists without its selected release"
    installed="$(selected_install_version "$mode")" || return 1
    version="$(resolve_compose_version "$installed")" || return 1
    validate_compose_version "$version"
    persist_private_value "$UPGRADE_VERSION_FILE" "$version"
  fi
  validate_compose_version "$version"
  printf '%s' "$version"
}

detect_upgrade_phase() {
  local phase
  phase="$(read_private_value "$UPGRADE_PHASE_FILE" || true)"
  if [[ -z "$phase" ]]; then
    phase=configured
  fi
  install_phase_rank "$phase" >/dev/null \
    || die "unknown upgrade checkpoint: $phase"
  printf '%s' "$phase"
}

persist_upgrade_phase() {
  persist_private_value "$UPGRADE_PHASE_FILE" "$1"
}

clear_upgrade_checkpoint() {
  # Remove the phase first. If cancellation lands between these operations,
  # the pinned release remains and the next upgrade safely restarts at phase 1.
  rm -f -- "$UPGRADE_PHASE_FILE" \
    || die "could not clear the completed upgrade phase"
  rm -f -- "$UPGRADE_VERSION_FILE" \
    || die "could not clear the completed upgrade release"
}

refuse_pending_upgrade() {
  local command="$1"
  if [[ -f "$UPGRADE_VERSION_FILE" || -f "$UPGRADE_PHASE_FILE" ]]; then
    die "an upgrade is incomplete; rerun '$self upgrade' before using $command"
  fi
}

require_completed_install_for_upgrade() {
  local state phase
  state="$(detect_install_state || true)"
  phase="$(read_private_value "$INSTALL_PHASE_FILE" || true)"
  case "$state" in
    awaiting-claim) ;;
    incomplete) die "the installation is incomplete; rerun '$self install' before upgrading" ;;
    uninstalled) die "the installation is uninstalled; rerun '$self install' before upgrading" ;;
    "") die "installation state is missing; rerun '$self install' to verify and reconstruct it before upgrading" ;;
    *) die "unknown installation state: $state" ;;
  esac
  [[ "$phase" == complete ]] \
    || die "the installation checkpoint is ${phase:-missing}; rerun '$self install' before upgrading"
}

recover_interrupted_install_mode() {
  local mode=""
  if [[ -f "$INSTALL_DIR/.env" ]]; then
    mode=compose
  fi
  if [[ -f "$ENV_FILE" ]]; then
    [[ -z "$mode" ]] || die "both Compose and native interrupted-install configuration files exist"
    mode=native
  fi
  if [[ -n "$mode" ]]; then
    [[ -f "$INSTALL_STATE_FILE" ]] || persist_private_value "$INSTALL_STATE_FILE" incomplete
    [[ -f "$INSTALL_PHASE_FILE" ]] || persist_install_phase configured
    # The mode file is the metadata commit marker. Write it only after the
    # recoverable configuration, state, and checkpoint are durable.
    persist_private_value "$MODE_FILE" "$mode"
    printf '%s' "$mode"
  fi
}

recover_interrupted_install_metadata() {
  local mode="$1"
  case "$mode" in
    compose)
      [[ -f "$INSTALL_DIR/.env" ]] \
        || die "Compose install metadata exists without its preserved environment file"
      ;;
    native)
      [[ -f "$ENV_FILE" ]] \
        || die "native install metadata exists without its preserved environment file"
      ;;
    *) return 0 ;;
  esac
  [[ -f "$INSTALL_STATE_FILE" ]] || persist_private_value "$INSTALL_STATE_FILE" incomplete
  [[ -f "$INSTALL_PHASE_FILE" ]] || persist_install_phase configured
}

sanitize_native_shared_env() {
  local temporary
  [[ -f "$ENV_FILE" ]] || die "native environment file was not found: $ENV_FILE"
  temporary="$(mktemp "$CONFIG_DIR/walnutcms.env.tmp.XXXXXXXX")"
  if ! awk '
    index($0, "PROCESS_ROLE=") != 1 &&
    index($0, "INSTANCE_ID=") != 1
  ' "$ENV_FILE" > "$temporary"; then
    rm -f -- "$temporary"
    die "could not remove process-specific values from the native environment file"
  fi
  local mode_count
  mode_count="$(grep -c '^WALNUTCMS_INSTALLATION_MODE=' "$temporary" || true)"
  if [[ "$mode_count" == 0 ]]; then
    write_env_value WALNUTCMS_INSTALLATION_MODE native >> "$temporary"
  elif [[ "$mode_count" != 1 ]] || ! grep -q '^WALNUTCMS_INSTALLATION_MODE="native"$' "$temporary"; then
    rm -f -- "$temporary"
    die "native environment contains an invalid WALNUTCMS_INSTALLATION_MODE"
  fi
  chmod 0640 "$temporary" || return 1
  mv -f -- "$temporary" "$ENV_FILE" || return 1
}

read_env_value() {
  local key="$1" line value
  line="$(grep -E "^${key}=" "$ENV_FILE" | tail -n1 || true)"
  value="${line#*=}"
  value="${value#\"}"
  value="${value%\"}"
  value="${value//\\\"/\"}"
  value="${value//\\\\/\\}"
  printf '%s' "$value"
}

ensure_base_tools() {
  require_command curl
  require_command sha256sum
  require_command tar
  tmp_dir="$(mktemp -d -t walnutcms-install.XXXXXXXX)"
}

detect_existing_mode() {
  [[ -f "$MODE_FILE" ]] || return 1
  tr -d '[:space:]' < "$MODE_FILE"
}

detect_install_state() {
  [[ -f "$INSTALL_STATE_FILE" ]] || return 1
  tr -d '[:space:]' < "$INSTALL_STATE_FILE"
}

# COMPOSE_FILE in .env names the manifests of this installation, including any
# that the operator added. Compose looks for relative names in the working
# directory.
compose() (
  cd "$INSTALL_DIR" || exit 1
  docker compose --project-directory "$INSTALL_DIR" --env-file "$INSTALL_DIR/.env" "$@"
)

compose_for_version() (
  local version="$1"
  shift
  export WALNUTCMS_VERSION="$version" WALNUTCMS_UPDATER_VERSION="$version"
  compose "$@"
)

compose_setup_status() {
  if [[ "$(read_compose_env_value COMPOSE_FILE)" == */compose.postgres.yml* ]]; then
    # Status also runs this, and must never restart a running database.
    compose up -d --no-recreate postgres >/dev/null
  fi
  compose run --rm -T --no-deps api setup status --json 2>/dev/null || return 1
}

native_setup_status() {
	[[ -x "$BIN_PATH" && -f "$ENV_FILE" ]] || return 1
	native_command setup status --json 2>/dev/null
}

native_command() {
  local key
  local -a environment=()
  for key in ENV DATABASE_URL JWT_SECRET APP_ENCRYPTION_KEY APP_URL BIND_ADDRESS PORT PROCESS_ROLE INSTANCE_ID PLUGIN_DIR LOCAL_STORAGE_DIR TRUSTED_PROXY_HOPS TRUSTED_PROXY_CIDRS TRUST_PROXY_HEADERS WALNUTCMS_INSTALLATION_MODE; do
    if grep -q -E "^${key}=" "$ENV_FILE"; then
      environment+=("$key=$(read_env_value "$key")")
    fi
  done
  runuser -u walnutcms -- env "${environment[@]}" "$BIN_PATH" "$@"
}

migrate_legacy_proxy_trust_env() {
  local legacy_value temporary
  [[ -f "$ENV_FILE" ]] || return 0
  if grep -q -E '^TRUSTED_PROXY_(HOPS|CIDRS)=' "$ENV_FILE"; then
    return 0
  fi

  legacy_value="$(read_env_value TRUST_PROXY_HEADERS)"
  case "$legacy_value" in
    true) legacy_value=1 ;;
    false|"") legacy_value=0 ;;
    *) die "legacy TRUST_PROXY_HEADERS must be true or false before upgrade" ;;
  esac

  temporary="$(mktemp "$CONFIG_DIR/walnutcms.env.tmp.XXXXXXXX")"
  if ! cp -- "$ENV_FILE" "$temporary"; then
    rm -f -- "$temporary"
    die "could not prepare the native proxy-trust migration"
  fi
  write_env_value TRUSTED_PROXY_HOPS "$legacy_value" >> "$temporary"
  if ! chmod 0640 "$temporary" || ! mv -f -- "$temporary" "$ENV_FILE"; then
    rm -f -- "$temporary"
    return 1
  fi
}

refuse_initialized_install() {
  local mode status="" install_state
  mode="$(detect_existing_mode || true)"
  case "$mode" in
	compose) status="$(compose_setup_status || true)" ;;
	native) status="$(native_setup_status || true)" ;;
    "") return ;;
    *) die "unknown existing installation mode: $mode" ;;
  esac
  if grep -q '"state":"initialized"' <<<"$status"; then
    install_state="$(detect_install_state || true)"
    case "$install_state" in
      incomplete|awaiting-claim)
        warn "verifying the existing initialized $mode installation"
        return
        ;;
      *) die "this instance is already initialized; use '$self upgrade' or '$self repair' instead" ;;
    esac
  fi
	if [[ -z "$status" && "$(cat "$INSTALL_STATE_FILE" 2>/dev/null || true)" != "incomplete" ]]; then
	  die "could not verify whether the existing instance is initialized; restore database access and retry"
	fi
  warn "resuming an incomplete $mode installation"
}

ensure_compose_services_ready() {
  compose up -d --remove-orphans --wait --wait-timeout "$COMPOSE_WAIT_TIMEOUT_SECONDS"
}

ensure_compose_services_ready_for_version() {
  local version="$1"
  compose_for_version "$version" up -d --remove-orphans --wait --wait-timeout "$COMPOSE_WAIT_TIMEOUT_SECONDS"
}

wait_for_native_services_ready() {
  local api_port bind_address readiness_host deadline
  api_port="$(read_env_value PORT || true)"
  api_port="${api_port:-8080}"
  bind_address="$(read_env_value BIND_ADDRESS || true)"
  case "${bind_address:-127.0.0.1}" in
    0.0.0.0) readiness_host=127.0.0.1 ;;
    ::) readiness_host='[::1]' ;;
    \[*\]) readiness_host="$bind_address" ;;
    *:*) readiness_host="[$bind_address]" ;;
    *) readiness_host="${bind_address:-127.0.0.1}" ;;
  esac
  deadline=$((SECONDS + NATIVE_READY_TIMEOUT_SECONDS))

  while ((SECONDS < deadline)); do
    if systemctl is-active --quiet walnutcms-api.service \
      && systemctl is-active --quiet walnutcms-worker.service \
      && curl --noproxy '*' --fail --silent --max-time 3 "http://${readiness_host}:${api_port}/readyz" >/dev/null \
      && curl --noproxy '*' --fail --silent --max-time 3 "http://${readiness_host}:8081/readyz" >/dev/null; then
      return 0
    fi
    sleep 2
  done

  systemctl --no-pager --full status walnutcms-api.service walnutcms-worker.service >&2 || true
  return 1
}

# The Caddyfile is a mounted file, so Compose does not notice when an upgrade
# changes it. Caddy checks the new routes and otherwise keeps the old ones.
reload_compose_proxy() {
  compose exec -T caddy caddy reload --config /etc/caddy/Caddyfile >/dev/null 2>&1 \
    || warn "the proxy did not load the new routes; run 'docker compose restart caddy' in $INSTALL_DIR"
}

# The updater reads the installed release when it starts, which an upgrade
# records only afterwards.
restart_compose_updater() {
  local version="$1"
  [[ -n "$(compose_for_version "$version" ps --quiet updater)" ]] || return 0
  compose_for_version "$version" restart updater \
    || warn "the updater did not restart; run 'docker compose restart updater' in $INSTALL_DIR"
}

install_release_bundle() {
  local version="$1" bundle="$tmp_dir/walnutcms-deploy.tar.gz"
  select_release_base "$version" || return 1
  fetch_verified walnutcms_deploy.tar.gz "$bundle" || return 1
  mkdir -p "$tmp_dir/deploy" || return 1
  tar -xzf "$bundle" -C "$tmp_dir/deploy" || return 1
}

# Matches the server's own rule for APP_URL, so a bad address is refused here
# and not after it is saved.
public_url_is_valid() {
  local url="$1" origin='^https?://[^/?#@[:space:]]+/?$' loopback='^http://(localhost|127\.0\.0\.1|\[::1\])(:[0-9]+)?/?$'
  [[ "$url" =~ $origin ]] || return 1
  [[ "$url" == https://* || "$url" =~ $loopback ]]
}

# Prints the Caddy site address of a public URL. Caddy manages HTTPS for an
# address without a scheme.
site_address_for() {
  local url="${1%/}"
  printf '%s' "${url#https://}"
}

# Prints the public URL for a typed domain, which needs no scheme. Anything that
# does not look like a domain is printed as it is, for public_url_is_valid.
public_url_for() {
  local url="${1,,}" domain='^[^/?#@:[:space:]]+\.[^/?#@:[:space:]]+(:[0-9]+)?/?$'
  if public_url_is_valid "http://$url"; then
    url="http://$url"
  elif [[ "$url" =~ $domain ]]; then
    url="https://$url"
  fi
  printf '%s' "$url"
}

# Sets app_url and site_address for the caller.
configure_public_url() {
  while true; do
    prompt "Domain for the CMS, for example cms.example.com"
    app_url="$(public_url_for "$answer")"
    if public_url_is_valid "$app_url"; then break; fi
    warn "enter only the domain that points to this server, such as cms.example.com; http:// works only for localhost"
  done
  site_address="$(site_address_for "$app_url")"
}

# Asks for the database: the one that this mode sets up on the given host, or an
# existing one. Sets database_choice, database_url and postgres_password for the
# caller.
configure_database() {
  local own="$1" host="$2"
  choose "Database: $own PostgreSQL or existing URL" "$own" "$own" existing
  database_choice="$answer"
  if [[ "$database_choice" == "$own" ]]; then
    postgres_password="$(random_hex)"
    database_url="postgres://walnutcms:${postgres_password}@${host}:5432/walnutcms?sslmode=disable"
    return
  fi
  while true; do
    prompt_secret "Existing PostgreSQL DATABASE_URL"
    if [[ "$answer" == postgres://* || "$answer" == postgresql://* ]]; then break; fi
    warn "DATABASE_URL must start with postgres:// or postgresql://"
  done
  database_url="$answer"
}

issue_compose_setup_token() {
  local status
  status="$(compose_setup_status)" || die "could not inspect setup status"
  if grep -q '"state":"initialized"' <<<"$status"; then
    log "Instance is already initialized; no setup token was issued."
    return
  fi
  log "One-time owner setup token"
  if grep -q '"state":"claim_ready"' <<<"$status"; then
    compose run --rm -T --no-deps api setup token create --rotate \
      || die "could not rotate the Compose owner setup token"
  else
    compose run --rm -T --no-deps api setup token create \
      || die "could not create the Compose owner setup token"
  fi
}

resume_compose_install() {
  local phase target_version
  [[ -f "$INSTALL_DIR/.env" ]] || die "cannot resume Compose install without $INSTALL_DIR/.env"
  [[ -f "$INSTALL_DIR/compose.yml" ]] || die "cannot resume Compose install without $INSTALL_DIR/compose.yml"
  [[ -f "$INSTALL_DIR/Caddyfile" ]] || die "cannot resume Compose install without $INSTALL_DIR/Caddyfile"
  chmod 0600 "$INSTALL_DIR/.env"
  compose config --quiet || die "the preserved Compose configuration is invalid"
  target_version="$(selected_install_version compose)"
  phase="$(detect_install_phase)"
  log "Resuming the existing Compose installation of $target_version without changing its configuration or secrets"
  if install_phase_before "$phase" artifacts-ready; then
    compose pull || die "could not pull the preserved Compose release"
    persist_install_phase artifacts-ready
    phase=artifacts-ready
  fi
  if install_phase_before "$phase" services-stopped; then
    # A resume may begin before the first schema exists, so the drain command
    # is not safe here. Stop surviving services before the ordinary migration.
    compose stop api worker || die "could not stop surviving Compose services"
    persist_install_phase services-stopped
    phase=services-stopped
  fi
  if install_phase_before "$phase" migrated; then
    compose run --rm -T migrate || die "Compose migration failed; the stopped services and checkpoint were preserved"
    persist_install_phase migrated
    phase=migrated
  fi
  if install_phase_before "$phase" services-started; then
    ensure_compose_services_ready \
      || die "the resumed Compose services did not become healthy"
    persist_install_phase services-started
    phase=services-started
  else
    ensure_compose_services_ready \
      || die "the checkpointed Compose services are not healthy"
  fi
  if install_phase_before "$phase" complete; then
    issue_compose_setup_token || die "could not finish Compose owner setup"
    persist_install_phase complete
  fi
  persist_private_value "$INSTALL_STATE_FILE" awaiting-claim
}

install_compose() {
  ensure_docker

  if [[ "$(detect_existing_mode || true)" == compose ]]; then
    resume_compose_install
    return
  fi

  local database_choice app_url site_address postgres_password="" database_url target_version
  target_version="$(initial_install_version)"
  install_release_bundle "$target_version"
  configure_database bundled postgres
  configure_public_url

  install -d -m 0750 "$INSTALL_DIR"
  install_compose_manifests

  local memory compose_env_tmp compose_files="$INSTALL_DIR/compose.yml"
  [[ "$database_choice" != bundled ]] || compose_files+=":$INSTALL_DIR/compose.postgres.yml"
  compose_files+=":$INSTALL_DIR/compose.updater.yml"
  compose_env_tmp="$(mktemp "$INSTALL_DIR/.env.tmp.XXXXXXXX")"
  {
	write_compose_env_value COMPOSE_FILE "$compose_files"
	write_compose_env_value WALNUTCMS_IMAGE "${WALNUTCMS_IMAGE:-$DEFAULT_IMAGE}"
	write_compose_env_value WALNUTCMS_VERSION "$target_version"
	write_compose_env_value CADDY_SITE_ADDRESS "$site_address"
	write_compose_env_value APP_URL "$app_url"
	write_compose_env_value DATABASE_URL "$database_url"
	[[ -n "$postgres_password" ]] && write_compose_env_value POSTGRES_PASSWORD "$postgres_password"
	write_compose_env_value JWT_SECRET "$(random_hex)"
	write_compose_env_value APP_ENCRYPTION_KEY "$(random_hex)"
	write_compose_env_value PLUGIN_RUNNER_SECRET "$(random_hex)"
	write_compose_env_value COMPOSE_PROFILES ""
	if memory="$(process_memory_mb api)"; then write_compose_env_value WALNUTCMS_API_MEMORY "${memory}m"; fi
	if memory="$(process_memory_mb worker)"; then write_compose_env_value WALNUTCMS_WORKER_MEMORY "${memory}m"; fi
	# The updater reads these. Each update first saves an encrypted backup.
	write_compose_env_value WALNUTCMS_INSTALL_DIR "$INSTALL_DIR"
	[[ -z "${WALNUTCMS_UPDATE_URL:-}" ]] || write_compose_env_value WALNUTCMS_UPDATE_URL "$UPDATE_URL"
	write_compose_env_value WALNUTCMS_RECOVERY_ENCRYPTION_KEY "$(random_hex)"
	write_compose_env_value WALNUTCMS_RECOVERY_STORAGE_PROVIDER local
  } > "$compose_env_tmp"
  chmod 0600 "$compose_env_tmp"
  mv -f -- "$compose_env_tmp" "$INSTALL_DIR/.env"
  install -d -m 0750 "$CONFIG_DIR"
  persist_private_value "$INSTALL_VERSION_FILE" "$target_version"
  persist_private_value "$INSTALL_STATE_FILE" incomplete
  persist_install_phase configured
  persist_private_value "$MODE_FILE" compose

  log "Pulling and starting WalnutCMS"
  resume_compose_install
  log "To update this server later, open Settings > Updates, or run: sudo bash install.sh upgrade"
  log "Sidecar plugins are off. To use them, turn them on in Plugins, or run: sudo bash install.sh plugins on"
}

is_debian_family() (
  [[ -r /etc/os-release ]] || exit 1
  # shellcheck disable=SC1091
  source /etc/os-release
  case "${ID:-}:${ID_LIKE:-}" in
    debian:*|ubuntu:*|*:*debian*) ;;
    *) exit 1 ;;
  esac
)

require_debian_family() {
  is_debian_family || die "native mode currently supports Debian and Ubuntu only"
}

# A new server often holds the package lock while it installs its first
# automatic updates.
apt_get() {
  DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=300 "$@" < /dev/null
}

# The lock timeout above does not cover the package lists.
apt_update() {
  local errors="$tmp_dir/apt-update.log" waited=0
  until LC_ALL=C apt_get update 2> "$errors"; do
    if ((waited >= 300)) || ! grep -q 'Could not get lock' "$errors"; then
      cat "$errors" >&2
      return 1
    fi
    ((waited > 0)) || log "Waiting for another package installation to finish"
    sleep 5
    waited=$((waited + 5))
  done
}

# Prints the version apt would install, or nothing for an unknown package.
apt_candidate() {
  LC_ALL=C apt-cache policy "$1" | awk '$1 == "Candidate:" && $2 != "(none)" { print $2 }'
}

add_apt_source() {
  local name="$1" key_url="$2" repository="$3" key="/etc/apt/keyrings/$1.asc"
  download "$key_url" "$tmp_dir/$name.asc" || return 1
  install -d -m 0755 /etc/apt/keyrings || return 1
  install -m 0644 "$tmp_dir/$name.asc" "$key" || return 1
  printf 'deb [arch=%s signed-by=%s] %s\n' "$(dpkg --print-architecture)" "$key" "$repository" \
    > "$tmp_dir/$name.list" || return 1
  install -m 0644 "$tmp_dir/$name.list" "/etc/apt/sources.list.d/$name.list" || return 1
  apt_update || return 1
}

# Prints this system's distribution and codename in Docker's repository, such
# as "ubuntu noble". Ubuntu derivatives name the Ubuntu release they follow.
docker_repository_suite() (
  # shellcheck disable=SC1091
  source /etc/os-release
  if [[ -n "${UBUNTU_CODENAME:-}" ]]; then
    printf 'ubuntu %s' "$UBUNTU_CODENAME"
  elif [[ "${ID:-}" == debian && -n "${VERSION_CODENAME:-}" ]]; then
    printf 'debian %s' "$VERSION_CODENAME"
  else
    exit 1
  fi
)

install_docker() {
  local suite distribution codename repository
  suite="$(is_debian_family && docker_repository_suite)" || return 1
  read -r distribution codename <<<"$suite"
  repository="https://download.docker.com/linux/$distribution"
  log "Installing Docker from Docker's package repository"
  apt_update || return 1
  if [[ -z "$(apt_candidate docker-ce)" ]]; then
    download "$repository/dists/$codename/Release" "$tmp_dir/docker-release" || return 1
    add_apt_source docker "$repository/gpg" "$repository $codename stable" || return 1
  fi
  # Another container runtime on this server may be in use, so never remove it.
  apt_get install -y --no-remove docker-ce docker-ce-cli containerd.io docker-compose-plugin || return 1
  systemctl enable --now docker || return 1
}

# Adds Compose to a Docker that is already here. Docker's repository, Ubuntu,
# and Debian each name the package differently, and an older docker-compose is
# the unsupported v1.
install_docker_compose() {
  local package version
  is_debian_family || return 1
  log "Adding Docker Compose"
  apt_update || return 1
  for package in docker-compose-plugin docker-compose-v2 docker-compose; do
    version="$(apt_candidate "$package")"
    if [[ -n "$version" ]] && dpkg --compare-versions "$version" ge 2; then
      apt_get install -y --no-remove --no-install-recommends "$package"
      return
    fi
  done
  return 1
}

ensure_docker() {
  if ! command -v docker >/dev/null 2>&1; then
    install_docker \
      || die "could not install Docker; install it from $DOCKER_HELP_URL and run the installer again"
  elif ! docker compose version >/dev/null 2>&1; then
    install_docker_compose \
      || die "could not add Docker Compose v2; install it from https://docs.docker.com/compose/install/ and run the installer again"
  fi
  docker compose version >/dev/null 2>&1 || die "Docker Compose v2 is required"
  docker info >/dev/null 2>&1 \
    || die "Docker is installed but not running; start it with 'systemctl start docker' and run the installer again"
}

# Ubuntu 22.04 has no Caddy package.
install_caddy() {
  if [[ -z "$(apt_candidate caddy)" ]]; then
    add_apt_source caddy-stable https://dl.cloudsmith.io/public/caddy/stable/gpg.key \
      "https://dl.cloudsmith.io/public/caddy/stable/deb/debian any-version main" || return 1
  fi
  apt_get install -y caddy || return 1
}

install_native_binary() {
  local arch artifact archive
  arch="$(detect_arch)" || return 1
  artifact="walnutcms_linux_${arch}.tar.gz"
  archive="$tmp_dir/$artifact"
  fetch_verified "$artifact" "$archive" || return 1
  mkdir -p "$tmp_dir/binary" || return 1
  tar -xzf "$archive" -C "$tmp_dir/binary" || return 1
  install_file_atomic "$tmp_dir/binary/walnutcms" "$BIN_PATH" 0755 || return 1
  install_restic || return 1
}

# Backups need restic 0.17 or newer, which Debian and Ubuntu packages are not.
# A recent restic already on the host is kept; otherwise a pinned release is
# installed after its checksum is verified.
readonly RESTIC_VERSION="0.20.0"
readonly RESTIC_PATH="/usr/local/bin/restic"

restic_checksum() {
  case "$1" in
    amd64) printf 0ccd9fa7885074a24603b051e01bf9bd8b5e45d6a1791e9d9887e9e9372107f7 ;;
    arm64) printf 1188daded239bccb5952a01d2ad33e77a0d3dc34f9d9fc1e7fdda618d44938ef ;;
    *) return 1 ;;
  esac
}

restic_is_current() {
  local output
  output="$(restic version 2>/dev/null)" || return 1
  [[ "$output" =~ ^restic\ ([0-9]+)\.([0-9]+)\. ]] || return 1
  ((10#${BASH_REMATCH[1]} > 0 || 10#${BASH_REMATCH[2]} >= 17))
}

install_restic() {
  local arch expected archive="$tmp_dir/restic.bz2"
  restic_is_current && return 0
  arch="$(detect_arch)" || return 1
  expected="$(restic_checksum "$arch")" || die "restic is not available for $arch"
  download "https://github.com/restic/restic/releases/download/v${RESTIC_VERSION}/restic_${RESTIC_VERSION}_linux_${arch}.bz2" "$archive" \
    || die "could not download restic $RESTIC_VERSION"
  printf '%s  %s\n' "$expected" "$archive" | sha256sum --check --status \
    || die "checksum verification failed for restic $RESTIC_VERSION"
  bunzip2 -c "$archive" > "$tmp_dir/restic" || return 1
  install_file_atomic "$tmp_dir/restic" "$RESTIC_PATH" 0755
}

install_file_atomic() {
  local source="$1" destination="$2" mode="$3" temporary
  temporary="${destination}.new.$$"
  rm -f -- "$temporary"
  if ! install -m "$mode" "$source" "$temporary" || ! mv -f -- "$temporary" "$destination"; then
    rm -f -- "$temporary"
    return 1
  fi
}

installed_native_version() {
  local version
  [[ -x "$BIN_PATH" ]] || die "native WalnutCMS binary was not found: $BIN_PATH"
  version="$("$BIN_PATH" version | awk 'NR == 1 && $1 == "WalnutCMS" { print $2 }')"
  [[ -n "$version" ]] || die "could not determine the installed WalnutCMS version"
  validate_compose_version "$version"
  printf '%s' "$version"
}

postgres_release_code() {
  local version="$1" major minor
  [[ "$version" =~ ([0-9]+)(\.([0-9]+))? ]] || return 1
  major="${BASH_REMATCH[1]}"
  minor="${BASH_REMATCH[3]:-0}"
  if ((10#$major >= 10)); then
    printf '%d' "$((10#$major * 100))"
  else
    printf '%d' "$((10#$major * 100 + 10#$minor))"
  fi
}

postgres_release_label() {
  local release="$1"
  if ((release >= 1000)); then
    printf '%d' "$((release / 100))"
  else
    printf '%d.%d' "$((release / 100))" "$((release % 100))"
  fi
}

# Runs psql against a database URL and keeps the password out of the process
# list. libpq does not accept a URL in PGDATABASE.
psql_url() {
  local url="$1" password=""
  shift
  if [[ "$url" =~ ^([a-z]+://[^:/?]*):([^/?]*)@(.*)$ ]]; then
    url="${BASH_REMATCH[1]}@${BASH_REMATCH[3]}"
    password="${BASH_REMATCH[2]//\\/\\\\}"
    password="$(printf '%b' "${password//%/\\x}")"
  fi
  PGPASSWORD="$password" PGCONNECT_TIMEOUT=10 psql --no-psqlrc --dbname="$url" "$@"
}

validate_postgres_client_compatibility() {
  local database_url="$1" server_version_num server_number server_release tool output client_release
  require_command psql
  require_command pg_dump
  require_command pg_restore
  if ! server_version_num="$(
    psql_url "$database_url" --set=ON_ERROR_STOP=1 --tuples-only --no-align \
      --command='SHOW server_version_num' 2>/dev/null
  )"; then
    die "could not connect to PostgreSQL with the supplied DATABASE_URL"
  fi
  server_version_num="$(tr -d '[:space:]' <<<"$server_version_num")"
  [[ "$server_version_num" =~ ^[0-9]+$ ]] || die "PostgreSQL returned an invalid server version"
  server_number="$((10#$server_version_num))"
  server_release="$((server_number / 100))"

  for tool in pg_dump pg_restore; do
    output="$("$tool" --version 2>/dev/null)" || die "could not determine $tool version"
    client_release="$(postgres_release_code "$output")" || die "could not parse $tool version: $output"
    if ((client_release < server_release)); then
      die "$tool $(postgres_release_label "$client_release") is older than PostgreSQL $(postgres_release_label "$server_release"); install a matching or newer PostgreSQL client and rerun"
    fi
  done
}

configure_local_postgres() {
  local password="$1"
  apt_get install -y postgresql || return 1
  systemctl enable --now postgresql || return 1
  if ! runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_roles WHERE rolname='walnutcms'" | grep -q 1; then
    runuser -u postgres -- createuser walnutcms || return 1
  fi
  # psql replaces :'password' only in SQL it reads from standard input.
  runuser -u postgres -- psql --set=ON_ERROR_STOP=1 --set=password="$password" \
    <<<"ALTER ROLE walnutcms WITH LOGIN PASSWORD :'password';" >/dev/null || return 1
  if ! runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_database WHERE datname='walnutcms'" | grep -q 1; then
    runuser -u postgres -- createdb --owner=walnutcms walnutcms || return 1
  fi
  if ! runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_database WHERE datname='walnutcms_recovery_verify'" | grep -q 1; then
    runuser -u postgres -- createdb --owner=walnutcms walnutcms_recovery_verify || return 1
  fi
}

ensure_updater_access_group() {
  getent group walnutcms-updater >/dev/null || groupadd --system walnutcms-updater || return 1
}

ensure_native_account() {
  getent group walnutcms >/dev/null || groupadd --system walnutcms || return 1
  ensure_updater_access_group || return 1
  id walnutcms >/dev/null 2>&1 \
    || useradd --system --gid walnutcms --home-dir "$STATE_DIR" --shell /usr/sbin/nologin walnutcms \
    || return 1
  install -d -o walnutcms -g walnutcms -m 0750 "$STATE_DIR" "$STATE_DIR/plugins" "$STATE_DIR/media" || return 1
  install -d -o root -g walnutcms -m 0750 "$CONFIG_DIR" || return 1
}

install_native_app_units() {
  local memory
  install -m 0644 "$tmp_dir/deploy/walnutcms-api.service" /etc/systemd/system/walnutcms-api.service || return 1
  # On a very small server, the share that the unit gives the API is too little
  # to start.
  if memory="$(process_memory_mb api)" && ((memory * 100 / 25 > $(meminfo_mb MemTotal))); then
    sed -i "s/^MemoryMax=.*/MemoryMax=${memory}M/" /etc/systemd/system/walnutcms-api.service || return 1
  fi
  install -m 0644 "$tmp_dir/deploy/walnutcms-worker.service" /etc/systemd/system/walnutcms-worker.service || return 1
  install -m 0644 "$tmp_dir/deploy/walnutcms-migrate.service" /etc/systemd/system/walnutcms-migrate.service || return 1
  install -m 0644 "$tmp_dir/deploy/walnutcms-plugin-runner.service" /etc/systemd/system/walnutcms-plugin-runner.service || return 1
  install -m 0644 "$tmp_dir/deploy/walnutcms-plugin-egress.service" /etc/systemd/system/walnutcms-plugin-egress.service || return 1
  ensure_native_plugin_runner || return 1
}

install_native_units() {
  ensure_updater_access_group || return 1
  install -d -o root -g root -m 0755 "$(dirname "$CONTROLLER_BIN_PATH")" || return 1
  install_file_atomic "$BIN_PATH" "$CONTROLLER_BIN_PATH" 0755 || return 1
  install_native_app_units || return 1
  mkdir -p -- "$CONFIG_DIR" || return 1
  if [[ ! -f "$CONFIG_DIR/controller-service.env" ]]; then
    local public_app_url
    public_app_url=""
    if [[ -f "$ENV_FILE" ]]; then public_app_url="$(read_env_value APP_URL || true)"; fi
    printf 'WALNUTCMS_CONTROLLER_PROGRESS_LISTEN=127.0.0.1:9444\n' > "$CONFIG_DIR/controller-service.env" || return 1
    if [[ "$public_app_url" == https://* ]]; then
      printf 'WALNUTCMS_CONTROLLER_PUBLIC_STATUS_URL=%s/_release\n' "${public_app_url%/}" >> "$CONFIG_DIR/controller-service.env" || return 1
    fi
    chmod 0600 "$CONFIG_DIR/controller-service.env" || return 1
  fi
  install -m 0644 "$tmp_dir/deploy/walnutcms-updater.service" /etc/systemd/system/walnutcms-updater.service || return 1
  install -m 0644 "$tmp_dir/deploy/walnutcms-updater.socket" /etc/systemd/system/walnutcms-updater.socket || return 1
  install -d -o root -g root -m 0755 "$(dirname "$UPDATER_INSTALLER_PATH")" || return 1
  install_file_atomic "$tmp_dir/deploy/install.sh" "$UPDATER_INSTALLER_PATH" 0755 || return 1
  if [[ -f "$tmp_dir/deploy/update-public-key.pem" && ! -f "$CONFIG_DIR/update-public-key.pem" ]]; then
    install -m 0644 "$tmp_dir/deploy/update-public-key.pem" "$CONFIG_DIR/update-public-key.pem" || return 1
  fi
  systemctl daemon-reload || return 1
  systemctl enable walnutcms-updater.socket walnutcms-updater.service || return 1
}

secure_updater_socket() {
  if [[ -S /run/walnutcms/updater.sock ]]; then
    chown root:walnutcms-updater /run/walnutcms/updater.sock || return 1
    chmod 0660 /run/walnutcms/updater.sock || return 1
  fi
}

start_native_updater() {
  if [[ "${WALNUTCMS_UPGRADE_INITIATOR:-}" == "update-agent" ]]; then
    # The agent exits itself after its installer child returns. Restarting the
    # unit here would kill that child with the service cgroup.
    systemctl start walnutcms-updater.socket walnutcms-updater.service || return 1
  else
    systemctl restart walnutcms-updater.socket walnutcms-updater.service || return 1
  fi
  secure_updater_socket || return 1
}

install_native_proxy_config() {
  local site_address="$1" rendered="$tmp_dir/Caddyfile.native.rendered"
  sed "s|__SITE_ADDRESS__|${site_address}|g" "$tmp_dir/deploy/Caddyfile.native" > "$rendered" || return 1
  # Validate before replacing the live file, and reload so upgrades pick up
  # route changes such as /_release on an already-running Caddy.
  caddy validate --adapter caddyfile --config "$rendered" || return 1
  install -m 0644 "$rendered" /etc/caddy/Caddyfile || return 1
  systemctl enable caddy || return 1
  systemctl reload-or-restart caddy || return 1
}

caddy_installed() { command -v caddy >/dev/null 2>&1; }

resume_native_proxy() {
  if [[ "$(read_env_value TRUSTED_PROXY_HOPS)" -le 0 ]]; then
    return 0
  fi
  local app_url site_address
  app_url="$(read_env_value APP_URL)"
  [[ "$app_url" =~ ^https?://[^/[:space:]]+/?$ ]] \
    || die "the preserved native APP_URL is missing or invalid"
  site_address="$(site_address_for "$app_url")"
  if ! caddy_installed; then
    install_caddy || return 1
  fi
  install_native_proxy_config "$site_address" || return 1
}

verify_native_proxy() {
  if [[ "$(read_env_value TRUSTED_PROXY_HOPS)" -le 0 ]]; then
    return 0
  fi
  require_command caddy
  [[ -f /etc/caddy/Caddyfile ]] \
    || die "completed native proxy checkpoint is missing /etc/caddy/Caddyfile"
  caddy validate --config /etc/caddy/Caddyfile >/dev/null \
    || die "completed native proxy checkpoint has an invalid Caddy configuration"
  systemctl is-active --quiet caddy \
    || die "completed native proxy checkpoint is not active: caddy"
}

install_compose_app_manifests() {
  install -m 0644 "$tmp_dir/deploy/compose.yml" "$INSTALL_DIR/compose.yml" || return 1
  install -m 0644 "$tmp_dir/deploy/compose.postgres.yml" "$INSTALL_DIR/compose.postgres.yml" || return 1
}

install_compose_manifests() {
  keep_compose_plugins_on || return 1
  install_compose_app_manifests || return 1
  install -m 0644 "$tmp_dir/deploy/compose.updater.yml" "$INSTALL_DIR/compose.updater.yml" || return 1
  if [[ -f "$tmp_dir/deploy/update-public-key.pem" && ! -f "$INSTALL_DIR/update-public-key.pem" ]]; then
    install -m 0644 "$tmp_dir/deploy/update-public-key.pem" "$INSTALL_DIR/update-public-key.pem" || return 1
  fi
  # Written in place: the running proxy has this very file mounted, and would
  # not see one that replaces it.
  cat -- "$tmp_dir/deploy/Caddyfile" > "$INSTALL_DIR/Caddyfile" || return 1
  chmod 0644 "$INSTALL_DIR/Caddyfile" || return 1
  # Installations from before the plugin runner have no runner secret. The
  # secret only authenticates the runner, so generating one never changes
  # existing data.
  ensure_compose_env_value PLUGIN_RUNNER_SECRET "$(random_hex)" || return 1
  local memory
  if memory="$(process_memory_mb api)"; then ensure_compose_env_value WALNUTCMS_API_MEMORY "${memory}m" || return 1; fi
  if memory="$(process_memory_mb worker)"; then ensure_compose_env_value WALNUTCMS_WORKER_MEMORY "${memory}m" || return 1; fi
}

# Up to v1.0.0-beta.1 the plugin services always ran. An upgrade from such a
# release keeps them running.
keep_compose_plugins_on() {
  local profiles
  [[ -f "$INSTALL_DIR/.env" && -f "$INSTALL_DIR/compose.yml" ]] || return 0
  grep -q "$COMPOSE_PLUGIN_PROFILE" "$INSTALL_DIR/compose.yml" && return 0
  if ! profiles="$(read_compose_env_value COMPOSE_PROFILES)"; then
    set_compose_env_value COMPOSE_PROFILES plugins
  elif [[ -n "$profiles" ]] && ! compose_plugin_profile_active; then
    set_compose_env_value COMPOSE_PROFILES "$profiles,plugins"
  fi
}

# append_env_line prints a file followed by one more line, adding the
# newline a hand-edited file may lack at its end.
append_env_line() {
  local file="$1" line="$2"
  cat -- "$file" || return 1
  if [[ -s "$file" && -n "$(tail -c1 -- "$file")" ]]; then
    printf '\n'
  fi
  printf '%s\n' "$line"
}

# Adds a setting to the Compose environment file unless it names it already.
ensure_compose_env_value() {
  [[ -f "$INSTALL_DIR/.env" ]] || return 0
  read_compose_env_value "$1" >/dev/null && return 0
  set_compose_env_value "$1" "$2"
}

set_compose_env_value() {
  local key="$1" value="$2" temporary
  temporary="$(mktemp "$INSTALL_DIR/.env.tmp.XXXXXXXX")" || return 1
  if ! { awk -v key="$key=" 'index($0, key) != 1' "$INSTALL_DIR/.env" > "$temporary" \
    && write_compose_env_value "$key" "$value" >> "$temporary" \
    && chmod 0600 "$temporary" \
    && mv -f -- "$temporary" "$INSTALL_DIR/.env"; }; then
    rm -f -- "$temporary"
    return 1
  fi
}

# ensure_native_plugin_runner prepares the plugin runner's account and its
# environment file. The runner gets the CMS URL, its secret, and the egress
# proxy, never the database URL or CMS keys.
ensure_native_plugin_runner() {
  local secret port temporary
  getent group walnutcms-plugins >/dev/null || groupadd --system walnutcms-plugins || return 1
  id walnutcms-plugins >/dev/null 2>&1 \
    || useradd --system --gid walnutcms-plugins --home-dir /var/lib/walnutcms-runner --shell /usr/sbin/nologin walnutcms-plugins \
    || return 1
  [[ -f "$ENV_FILE" ]] || return 1
  ensure_native_env_value PLUGIN_RUNNER_SECRET "$(random_hex)" || return 1
  secret="$(read_env_value PLUGIN_RUNNER_SECRET)"
  port="$(read_env_value PORT)"
  port="${port:-8080}"
  temporary="$(mktemp "$CONFIG_DIR/plugin-runner.env.tmp.XXXXXXXX")" || return 1
  if ! {
    write_env_value PLUGIN_RUNNER_CMS_URL "http://127.0.0.1:${port}"
    write_env_value PLUGIN_RUNNER_SECRET "$secret"
    write_env_value PLUGIN_RUNNER_EGRESS_PROXY http://127.0.0.1:3128
  } > "$temporary"; then
    rm -f -- "$temporary"
    return 1
  fi
  chmod 0600 "$temporary" || return 1
  mv -f -- "$temporary" "$CONFIG_DIR/plugin-runner.env" || return 1
  temporary="$(mktemp "$CONFIG_DIR/plugin-egress.env.tmp.XXXXXXXX")" || return 1
  write_env_value PLUGIN_EGRESS_CMS_URL "http://127.0.0.1:${port}" > "$temporary" || { rm -f -- "$temporary"; return 1; }
  chmod 0600 "$temporary" || return 1
  mv -f -- "$temporary" "$CONFIG_DIR/plugin-egress.env"
}

# Sidecar plugins are optional: a runner that fails to start leaves the CMS
# running and shows on the plugins page. An admin turns the services on, so
# the installer restarts only the ones that are on.
restart_native_plugin_services() {
  local unit enabled=()
  for unit in "${NATIVE_PLUGIN_UNITS[@]}"; do
    if systemctl is-enabled --quiet "$unit"; then
      enabled+=("$unit")
    fi
  done
  if (( ${#enabled[@]} > 0 )) && ! systemctl restart "${enabled[@]}"; then
    warn "the sidecar plugin services did not restart; the CMS runs without them (systemctl status walnutcms-plugin-runner.service)"
  fi
}

# Lists the active profiles, one per line. Compose ignores spaces around them.
compose_profiles() {
  { read_compose_env_value COMPOSE_PROFILES || true; } | tr ',' '\n' | sed 's/^[[:space:]]*//; s/[[:space:]]*$//; /^$/d'
}

compose_plugin_profile_active() {
  [[ $'\n'"$(compose_profiles)"$'\n' == *$'\nplugins\n'* ]]
}

compose_profiles_without_plugins() {
  compose_profiles | awk '$0 != "plugins"' | paste -sd, -
}

remove_compose_plugins() {
  COMPOSE_PROFILES=plugins compose rm --stop --force plugin-egress plugin-runner
}

# The updater does the same for the Plugins page (plugin_services.go).
plugins_command() {
  local state="${1,,}" mode profiles previous
  [[ "$state" == on || "$state" == off ]] || { usage; die "choose plugins on or plugins off"; }
  mode="$(detect_existing_mode || true)"
  case "$mode" in
    compose)
      grep -q "$COMPOSE_PLUGIN_PROFILE" "$INSTALL_DIR/compose.yml" \
        || die "the installed release always runs its plugin services; upgrade it first"
      profiles="$(compose_profiles_without_plugins)"
      previous="$(plugins_state compose)"
      if [[ "$state" == on ]]; then
        set_compose_env_value COMPOSE_PROFILES "${profiles:+$profiles,}plugins" || die "could not change $INSTALL_DIR/.env"
        if ! compose up -d --no-deps plugin-egress plugin-runner; then
          if [[ "$previous" == off ]]; then
            # One of the two may be running.
            remove_compose_plugins || true
            set_compose_env_value COMPOSE_PROFILES "$profiles" || true
          fi
          die "the plugin services did not start"
        fi
      else
        remove_compose_plugins || die "the plugin services did not stop"
        set_compose_env_value COMPOSE_PROFILES "$profiles" || die "could not change $INSTALL_DIR/.env"
      fi
      ;;
    native)
      if [[ "$state" == on ]]; then
        previous="$(plugins_state native)"
        if ! systemctl enable --now "${NATIVE_PLUGIN_UNITS[@]}"; then
          # systemd enables units before it starts them, and keeps retrying.
          [[ "$previous" == on ]] || systemctl disable --now "${NATIVE_PLUGIN_UNITS[@]}" || true
          die "the plugin services did not start"
        fi
      else
        systemctl disable --now "${NATIVE_PLUGIN_UNITS[@]}" || die "the plugin services did not stop"
      fi
      ;;
    *) die "no WalnutCMS installation was found" ;;
  esac
  log "Sidecar plugins are $state"
}

reset_password_command() {
  local email="$1" mode version
  [[ -n "$email" ]] || { usage; die "enter the email address of the account"; }
  mode="$(detect_existing_mode || true)"
  case "$mode" in
    compose) version="$(read_compose_env_value WALNUTCMS_VERSION || true)" ;;
    native) version="$(installed_native_version)" ;;
    *) die "no WalnutCMS installation was found" ;;
  esac
  # The first release has no such command and would start a server instead.
  [[ "$version" != v1.0.0-beta.1 ]] || die "$version cannot do this; upgrade it first"
  if [[ "$mode" == compose ]]; then
    compose run --rm -T --no-deps api user reset-password "$email"
  else
    native_command user reset-password "$email"
  fi
}

stop_native_services_if_present() {
  local unit
  for unit in walnutcms-api.service walnutcms-worker.service; do
    # A cancelled first install may not have written either unit yet. Missing
    # units are safe to skip; a real stop failure must abort before replacement.
    if systemctl cat "$unit" >/dev/null 2>&1; then
      systemctl stop "$unit" || return 1
    fi
  done
}

selected_native_database_mode() {
  local database_url="$1" mode
  mode="$(read_private_value "$INSTALL_DATABASE_MODE_FILE" || true)"
  if [[ -z "$mode" ]]; then
    # Legacy installers generated exactly this local-PostgreSQL URL shape. Any
    # other preserved URL came from the existing-database path.
    if [[ "$database_url" == postgres://walnutcms:*@127.0.0.1:5432/walnutcms\?sslmode=disable ]]; then
      mode=local
    else
      mode=existing
    fi
    persist_private_value "$INSTALL_DATABASE_MODE_FILE" "$mode"
  fi
  case "$mode" in
    local|existing) printf '%s' "$mode" ;;
    *) die "unknown preserved native database mode: $mode" ;;
  esac
}

configure_preserved_local_postgres() {
  local database_url="$1" password
  [[ "$database_url" == postgres://walnutcms:*@127.0.0.1:5432/walnutcms\?sslmode=disable ]] \
    || die "the preserved local PostgreSQL URL is invalid"
  password="${database_url#postgres://walnutcms:}"
  password="${password%@127.0.0.1:5432/walnutcms\?sslmode=disable}"
  [[ -n "$password" ]] || die "the preserved local PostgreSQL password is missing"
  configure_local_postgres "$password" || return 1
}

# Adds a setting to the native environment file unless it has a value already.
ensure_native_env_value() {
  local key="$1" value="$2" temporary
  [[ -z "$(read_env_value "$key")" ]] || return 0
  temporary="$(mktemp "$CONFIG_DIR/walnutcms.env.tmp.XXXXXXXX")" || return 1
  if ! { append_env_line "$ENV_FILE" "$(write_env_value "$key" "$value")" > "$temporary" \
    && chown root:walnutcms "$temporary" \
    && chmod 0640 "$temporary" \
    && mv -f -- "$temporary" "$ENV_FILE"; }; then
    rm -f -- "$temporary"
    return 1
  fi
}

ensure_native_recovery_scratch() {
  local database_url mode
  database_url="$(read_env_value DATABASE_URL)" || return 1
  mode="$(selected_native_database_mode "$database_url")" || return 1
  [[ "$mode" == local ]] || return 0
  if ! runuser -u postgres -- psql -tAc "SELECT 1 FROM pg_database WHERE datname='walnutcms_recovery_verify'" | grep -q 1; then
    runuser -u postgres -- createdb --owner=walnutcms walnutcms_recovery_verify || return 1
  fi
  ensure_native_env_value WALNUTCMS_RECOVERY_TEST_DATABASE_URL \
    "${database_url/\/walnutcms\?/\/walnutcms_recovery_verify\?}"
}

# The updater needs both to save an encrypted backup before each update.
ensure_native_recovery_settings() {
  ensure_native_env_value WALNUTCMS_RECOVERY_ENCRYPTION_KEY "$(random_hex)" || return 1
  ensure_native_env_value WALNUTCMS_RECOVERY_STORAGE_PROVIDER local
}

resume_native_install() {
  [[ -f "$ENV_FILE" ]] || die "cannot reinstall native deployment without $ENV_FILE"
  local database_url database_mode target_version phase installed_version unit needs_bundle=false
  database_url="$(read_env_value DATABASE_URL)"
  [[ "$database_url" == postgres://* || "$database_url" == postgresql://* ]] \
    || die "the preserved native DATABASE_URL is missing or invalid"
  target_version="$(selected_install_version native)"
  database_mode="$(selected_native_database_mode "$database_url")"
  phase="$(detect_install_phase)"

  if install_phase_before "$phase" database-ready; then
    if [[ "$database_mode" == local ]]; then
      configure_preserved_local_postgres "$database_url" \
        || die "could not restore the preserved local PostgreSQL configuration"
    fi
    validate_postgres_client_compatibility "$database_url"
    persist_install_phase database-ready
    phase=database-ready
  else
    validate_postgres_client_compatibility "$database_url"
  fi

  if install_phase_before "$phase" runtime-ready; then
    needs_bundle=true
  elif install_phase_before "$phase" proxy-ready \
    && [[ "$(read_env_value TRUSTED_PROXY_HOPS)" -gt 0 ]]; then
    needs_bundle=true
  fi
  if [[ "$needs_bundle" == true ]]; then
    install_release_bundle "$target_version" \
      || die "could not download the preserved native release $target_version"
  fi

  if install_phase_before "$phase" services-stopped; then
    stop_native_services_if_present \
      || die "could not stop the native services before replacing runtime files"
    persist_install_phase services-stopped
    phase=services-stopped
  elif install_phase_before "$phase" services-started; then
    # Reconcile drift before a resumed migration. A service manually started
    # after the checkpoint must not be allowed to race later phases.
    stop_native_services_if_present \
      || die "could not stop native service drift before resuming installation"
  fi

  if install_phase_before "$phase" runtime-ready; then
    ensure_native_account || die "could not restore the native service account"
    install_native_binary || die "could not install the preserved native release"
    install_native_units || die "could not install the native systemd units"
    sanitize_native_shared_env || die "could not sanitize the preserved native environment"
    chown root:walnutcms "$ENV_FILE"
    chmod 0640 "$ENV_FILE"
    persist_install_phase runtime-ready
    phase=runtime-ready
  else
    installed_version="$(installed_native_version)"
    [[ "$installed_version" == "$target_version" ]] \
      || die "the installed native binary is $installed_version, expected preserved release $target_version"
    for unit in walnutcms-api.service walnutcms-worker.service walnutcms-migrate.service; do
      systemctl cat "$unit" >/dev/null 2>&1 || die "completed native runtime checkpoint is missing $unit"
    done
  fi

  if install_phase_before "$phase" proxy-ready; then
    resume_native_proxy || die "could not restore the preserved native proxy configuration"
    persist_install_phase proxy-ready
    phase=proxy-ready
  else
    verify_native_proxy
  fi

  if install_phase_before "$phase" migrated; then
    log "Migrating the preserved native deployment"
    # The migrate unit drains running processes first, which needs a schema that
    # a new database does not have. The services are already stopped here.
    native_command migrate \
      || die "native migration failed; services remain stopped at the migration checkpoint"
    persist_install_phase migrated
    phase=migrated
  else
    native_command schema check >/dev/null \
      || die "completed native migration checkpoint failed schema verification"
  fi

  if install_phase_before "$phase" services-started; then
    systemctl enable walnutcms-api.service walnutcms-worker.service \
      || die "could not enable the native services"
    secure_updater_socket || die "could not isolate the privileged updater socket"
    systemctl restart walnutcms-api.service walnutcms-worker.service \
      || die "could not start the native services with the preserved release"
    wait_for_native_services_ready \
      || die "the native services did not become ready; the migrated checkpoint was preserved"
    if [[ -f "$PLUGIN_SERVICES_FILE" ]]; then
      systemctl enable "${NATIVE_PLUGIN_UNITS[@]}" || warn "could not turn the plugin services on again"
    fi
    restart_native_plugin_services
    persist_install_phase services-started
    phase=services-started
  else
    wait_for_native_services_ready \
      || die "the checkpointed native services are not ready"
  fi

  if install_phase_before "$phase" complete; then
    issue_native_setup_token || die "could not finish native owner setup"
    persist_install_phase complete
  fi
  persist_private_value "$INSTALL_STATE_FILE" awaiting-claim
  start_native_updater || die "could not start the native update service"
  if ! systemctl is-enabled --quiet walnutcms-plugin-runner.service; then
    log "Sidecar plugins are off. To use them, turn them on in Plugins, or run: sudo bash install.sh plugins on"
  fi
}

install_native() {
  require_debian_family
  require_command systemctl
  local existing_mode install_state
  existing_mode="$(detect_existing_mode || true)"
  install_state="$(detect_install_state || true)"
  if [[ "$existing_mode" == native ]]; then
    case "$install_state" in
      incomplete|awaiting-claim|uninstalled)
        resume_native_install
        return
        ;;
      *) die "cannot safely resume native deployment with unknown install state: ${install_state:-missing}" ;;
    esac
  fi

  log "Installing native prerequisites"
  apt_update || die "could not refresh the package lists"
  apt_get install -y bzip2 ca-certificates curl postgresql-client

  local database_choice database_url postgres_password="" app_url site_address target_version
  local bind_address=0.0.0.0 proxy_hops=0
  target_version="$(initial_install_version)"
  configure_database local 127.0.0.1
  if confirm "Configure Caddy reverse proxy and HTTPS" yes; then
    bind_address=127.0.0.1
    proxy_hops=1
  fi
  configure_public_url

  install -d -m 0750 "$CONFIG_DIR"
  local native_env_tmp
  native_env_tmp="$(mktemp "$CONFIG_DIR/walnutcms.env.tmp.XXXXXXXX")"
  {
    write_env_value ENV production
    write_env_value WALNUTCMS_INSTALLATION_MODE native
    write_env_value DATABASE_URL "$database_url"
    if [[ "$database_choice" == local ]]; then
      write_env_value WALNUTCMS_RECOVERY_TEST_DATABASE_URL \
        "${database_url/\/walnutcms\?/\/walnutcms_recovery_verify\?}"
    fi
    write_env_value JWT_SECRET "$(random_hex)"
    write_env_value APP_ENCRYPTION_KEY "$(random_hex)"
    write_env_value WALNUTCMS_RECOVERY_ENCRYPTION_KEY "$(random_hex)"
    write_env_value WALNUTCMS_RECOVERY_STORAGE_PROVIDER local
    write_env_value APP_URL "$app_url"
    write_env_value BIND_ADDRESS "$bind_address"
    write_env_value PORT 8080
    write_env_value PLUGIN_DIR "$STATE_DIR/plugins"
    write_env_value LOCAL_STORAGE_DIR "$STATE_DIR/media"
    write_env_value PLUGIN_RUNNER_SECRET "$(random_hex)"
    write_env_value TRUSTED_PROXY_HOPS "$proxy_hops"
  } > "$native_env_tmp"
  chmod 0600 "$native_env_tmp"
  mv -f -- "$native_env_tmp" "$ENV_FILE"
  persist_private_value "$INSTALL_VERSION_FILE" "$target_version"
  persist_private_value "$INSTALL_DATABASE_MODE_FILE" "$database_choice"
  persist_private_value "$INSTALL_STATE_FILE" incomplete
  persist_install_phase configured
  persist_private_value "$MODE_FILE" native

  log "Installing, migrating, and starting WalnutCMS"
  resume_native_install
}

issue_native_setup_token() {
  local status
  status="$(native_setup_status)" || die "could not inspect setup status"
  log "One-time owner setup token"
  if grep -q '"state":"claim_ready"' <<<"$status"; then
	native_command setup token create --rotate \
      || die "could not rotate the native owner setup token"
  elif grep -q '"state":"token_required"' <<<"$status"; then
	native_command setup token create \
      || die "could not create the native owner setup token"
  else
    log "Instance is already initialized; no setup token was issued."
  fi
}

install_command() {
  local mode install_state
  refuse_pending_upgrade install
  mode="$(detect_existing_mode || true)"
  if [[ -z "$mode" ]]; then
    mode="$(recover_interrupted_install_mode)"
  else
    recover_interrupted_install_metadata "$mode"
  fi
  install_state="$(detect_install_state || true)"
  if [[ "$install_state" == uninstalled && ( "$mode" == compose || "$mode" == native ) ]]; then
    warn "reinstalling the preserved $mode deployment"
  else
    refuse_initialized_install
  fi
  ensure_base_tools
  if [[ -z "$mode" ]]; then
    command -v docker >/dev/null 2>&1 || is_debian_family \
      || die "this system needs Docker first; install it from $DOCKER_HELP_URL and run the installer again"
    choose "Deployment mode: compose or native" compose compose native
    mode="$answer"
  fi
  prepare_server_memory
  case "$mode" in
    compose) install_compose ;;
    native) install_native ;;
    *) die "choose compose or native" ;;
  esac
}

resume_compose_upgrade() {
  local target_version phase
  target_version="$(selected_upgrade_version compose)"
  phase="$(detect_upgrade_phase)"
  log "Upgrading Compose installation to pinned release $target_version"

  if install_phase_before "$phase" artifacts-ready; then
    install_release_bundle "$target_version" \
      || die "could not download Compose upgrade release $target_version"
    install_compose_manifests \
      || die "could not install the Compose manifests for $target_version"
    compose_for_version "$target_version" config --quiet \
      || die "the Compose upgrade manifests are invalid"
    compose_for_version "$target_version" pull \
      || die "could not pull Compose upgrade release $target_version"
    persist_upgrade_phase artifacts-ready
    phase=artifacts-ready
  else
    compose_for_version "$target_version" config --quiet \
      || die "the checkpointed Compose upgrade configuration is invalid"
  fi

  if install_phase_before "$phase" migrated; then
    # The new migration image drains old API and worker work. If a process
    # cannot acknowledge the barrier, the upgrade fails instead of racing it.
    compose_for_version "$target_version" run --rm -T migrate migrate --drain \
      || die "Compose upgrade migration failed at the preserved checkpoint"
    persist_upgrade_phase migrated
    phase=migrated
  fi

  if install_phase_before "$phase" services-started; then
    ensure_compose_services_ready_for_version "$target_version" \
      || die "Compose release $target_version did not become healthy"
    reload_compose_proxy
    persist_upgrade_phase services-started
    phase=services-started
  else
    # A cancellation can land after the service checkpoint but before the
    # durable version commit. Reconcile the pinned target and prove it is still
    # healthy before committing or clearing that checkpoint.
    ensure_compose_services_ready_for_version "$target_version" \
      || die "checkpointed Compose release $target_version is not healthy"
  fi

  if install_phase_before "$phase" complete; then
    # Commit the durable version only after the new services are healthy. An
    # interruption between these atomic writes resumes at services-started.
    persist_compose_version "$target_version"
    restart_compose_updater "$target_version"
    persist_private_value "$INSTALL_VERSION_FILE" "$target_version"
    persist_install_phase complete
    persist_upgrade_phase complete
  fi
  clear_upgrade_checkpoint
}

resume_native_upgrade() {
  require_debian_family
  require_command systemctl
  local target_version phase installed_version unit
  target_version="$(selected_upgrade_version native)"
  phase="$(detect_upgrade_phase)"
  migrate_legacy_proxy_trust_env
  ensure_native_recovery_scratch || die "could not configure the local recovery verification database"
  ensure_native_recovery_settings || die "could not configure the backup made before updates"
  log "Upgrading native installation to pinned release $target_version"

  # Release downloads live in the installer's temporary directory. Recreate
  # them when resuming any phase that still has to replace runtime files.
  if install_phase_before "$phase" runtime-ready; then
    install_release_bundle "$target_version" \
      || die "could not download native upgrade release $target_version"
    if install_phase_before "$phase" artifacts-ready; then
      persist_upgrade_phase artifacts-ready
      phase=artifacts-ready
    fi
  fi

  # Legacy upgrades checkpointed services-stopped before replacing the binary.
  # Keep those installs stopped while resuming. Fresh upgrades leave API and
  # worker running so migrate --drain can fence them before schema changes.
  if [[ "$phase" == "services-stopped" ]]; then
    stop_native_services_if_present \
      || die "could not stop native service drift before resuming the upgrade"
  fi

  if install_phase_before "$phase" runtime-ready; then
    if [[ -x "$BIN_PATH" ]]; then
      installed_version="$(installed_native_version)"
      if [[ "$installed_version" != "$target_version" ]]; then
        install -m 0755 "$BIN_PATH" "${BIN_PATH}.previous" \
          || die "could not preserve the earlier native binary"
      fi
    fi
    install_native_binary || die "could not install native release $target_version"
    install_native_units || die "could not install the upgraded native systemd units"
    resume_native_proxy || die "could not update the native proxy configuration"
    sanitize_native_shared_env || die "could not sanitize the preserved native environment"
    chown root:walnutcms "$ENV_FILE"
    chmod 0640 "$ENV_FILE"
    installed_version="$(installed_native_version)"
    [[ "$installed_version" == "$target_version" ]] \
      || die "the installed native binary is $installed_version, expected upgrade release $target_version"
    persist_upgrade_phase runtime-ready
    phase=runtime-ready
  else
    installed_version="$(installed_native_version)"
    [[ "$installed_version" == "$target_version" ]] \
      || die "the checkpointed native binary is $installed_version, expected upgrade release $target_version"
    for unit in walnutcms-api.service walnutcms-worker.service walnutcms-migrate.service; do
      systemctl cat "$unit" >/dev/null 2>&1 \
        || die "checkpointed native upgrade is missing $unit"
    done
  fi

  if install_phase_before "$phase" migrated; then
    # Agent upgrades already hold the maintenance barrier that fenced the
    # recovery dump. Manual upgrades acquire that barrier in the migrate unit.
    if [[ "${WALNUTCMS_UPGRADE_INITIATOR:-}" == "update-agent" ]]; then
      [[ "${WALNUTCMS_MAINTENANCE_HELD:-}" == "1" ]] \
        || die "the update agent must hold maintenance before migration"
      native_command migrate || {
        warn "migration failed; the earlier binary is preserved at ${BIN_PATH}.previous"
        die "resolve the migration failure and rerun the upgrade"
      }
    elif ! systemctl start walnutcms-migrate.service; then
      warn "migration failed; the earlier binary is preserved at ${BIN_PATH}.previous"
      die "resolve the migration failure and rerun the upgrade"
    fi
    persist_upgrade_phase migrated
    phase=migrated
  else
    native_command schema check >/dev/null \
      || die "checkpointed native upgrade failed schema verification"
  fi

  # The agent keeps writes drained from before its recovery dump through the
  # migration. Reopen traffic before service readiness probes, which correctly
  # return 503 while maintenance remains active.
  release_agent_maintenance

  if install_phase_before "$phase" services-started; then
    systemctl enable walnutcms-api.service walnutcms-worker.service \
      || die "could not enable the upgraded native services"
    secure_updater_socket || die "could not isolate the privileged updater socket"
    systemctl restart walnutcms-api.service walnutcms-worker.service \
      || die "could not start upgraded native release $target_version"
    wait_for_native_services_ready \
      || die "upgraded native release $target_version did not become ready; the migrated checkpoint was preserved"
    restart_native_plugin_services
    persist_upgrade_phase services-started
    phase=services-started
  else
    # Cancellation can land after readiness succeeds but before the version
    # commit. Prove both pinned-release processes are still ready on retry.
    wait_for_native_services_ready \
      || die "checkpointed native release $target_version is not ready"
  fi

  if install_phase_before "$phase" complete; then
    persist_private_value "$INSTALL_VERSION_FILE" "$target_version"
    persist_install_phase complete
    persist_upgrade_phase complete
  fi
  clear_upgrade_checkpoint
  start_native_updater || die "could not start the upgraded native update service"
}

# The controller switches releases itself, then calls this to apply the same
# release's deployment bundle. Upgrades apply everything: application units or
# manifests, controller, updater and proxy routes. Rollbacks to an older release
# (scope "application") replace only the application's files, so the controller
# side never moves backwards.
sync_deploy_command() {
  local bundle="${WALNUTCMS_DEPLOY_BUNDLE:-}" scope="${WALNUTCMS_DEPLOY_SCOPE:-full}" mode
  mode="$(detect_existing_mode || true)"
  # The updater container has the installation directory, but not $CONFIG_DIR.
  [[ -n "$mode" || ! -f "$INSTALL_DIR/.env" ]] || mode=compose
  [[ "$mode" == native || "$mode" == compose ]] || die "no WalnutCMS installation was found"
  [[ "$bundle" == /* && -f "$bundle" ]] \
    || die "WALNUTCMS_DEPLOY_BUNDLE must name the verified deployment bundle"
  [[ "$scope" == full || "$scope" == application ]] \
    || die "WALNUTCMS_DEPLOY_SCOPE must be full or application"
  ensure_base_tools
  mkdir -p "$tmp_dir/deploy"
  tar -xzf "$bundle" -C "$tmp_dir/deploy" || die "could not extract the deployment bundle"
  case "$mode:$scope" in
    compose:full) install_compose_manifests || die "could not install the Compose manifests" ;;
    compose:application) install_compose_app_manifests || die "could not install the Compose manifests" ;;
    native:full)
      # The v1.0.0-beta.1 controller installs a binary that only root can run.
      chmod 0755 "$BIN_PATH" || die "could not make $BIN_PATH executable"
      install_native_units || die "could not install the native systemd units"
      resume_native_proxy || die "could not update the native proxy configuration"
      ;;
    native:application)
      install_native_app_units || die "could not install the native application units"
      systemctl daemon-reload || die "could not reload systemd units"
      ;;
  esac
  # Later installer runs start from the release that the controller installed.
  [[ "$mode" == compose ]] || persist_private_value "$INSTALL_VERSION_FILE" "$(installed_native_version)"
}

upgrade_command() {
  ensure_base_tools
  local mode
  mode="$(detect_existing_mode || true)"
  [[ -n "$mode" ]] || die "no WalnutCMS installation was found"
  case "$mode" in
    compose|native) ;;
    *) die "unknown installation mode: $mode" ;;
  esac
  # Validate install completion before selected_upgrade_version can create a
  # target checkpoint or any runtime phase can be skipped.
  require_completed_install_for_upgrade
  prepare_server_memory
  case "$mode" in
    compose)
	  resume_compose_upgrade
      ;;
    native)
	  resume_native_upgrade
      ;;
  esac
  log "Upgrade complete"
}

repair_command() {
  refuse_pending_upgrade repair
  ensure_base_tools
  local mode
  mode="$(detect_existing_mode || true)"
  [[ -n "$mode" ]] || die "no WalnutCMS installation was found"
  case "$mode" in
    compose)
      docker compose version >/dev/null
      compose config --quiet
      ensure_compose_services_ready \
        || die "the repaired Compose services did not become healthy"
      ;;
    native)
      local target_version
      target_version="$(installed_native_version)"
      install_release_bundle "$target_version"
      install_native_units
	  sanitize_native_shared_env
      ensure_native_recovery_scratch || die "could not configure the local recovery verification database"
      ensure_native_recovery_settings || die "could not configure the backup made before updates"
      chown root:walnutcms "$ENV_FILE"
      chmod 0640 "$ENV_FILE"
      chown -R walnutcms:walnutcms "$STATE_DIR"
      start_native_updater || die "could not start the repaired native update service"
      systemctl restart walnutcms-api.service walnutcms-worker.service
      wait_for_native_services_ready \
        || die "the repaired native services did not become ready"
      ;;
  esac
  log "Repair complete"
}

memory_limit() {
  local mode="$1" role="$2" limit
  if [[ "$mode" == compose ]]; then
    limit="$(read_compose_env_value "WALNUTCMS_${role^^}_MEMORY" || true)"
  else
    limit="$(systemctl show --property=MemoryMax --value "walnutcms-$role.service" 2>/dev/null || true)"
    if [[ "$limit" =~ ^[0-9]+$ ]]; then limit="$((limit / 1048576)) MB"; else limit=""; fi
  fi
  printf '%s' "${limit:-none}"
}

plugins_state() {
  if [[ "$1" == native ]]; then
    systemctl is-enabled --quiet walnutcms-plugin-runner.service && printf on || printf off
  elif compose_plugin_profile_active \
    || ! grep -q "$COMPOSE_PLUGIN_PROFILE" "$INSTALL_DIR/compose.yml"; then
    printf on
  else
    printf off
  fi
}

status_command() {
  local mode
  mode="$(detect_existing_mode || true)"
  [[ -n "$mode" ]] || die "no WalnutCMS installation was found"
  printf 'Installation mode: %s\n' "$mode"
  printf 'Memory: %s MB, %s MB available\n' "$(meminfo_mb MemTotal)" "$(meminfo_mb MemAvailable)"
  printf 'Swap: %s MB, %s MB free\n' "$(meminfo_mb SwapTotal)" "$(meminfo_mb SwapFree)"
  printf 'Memory limits: API %s, worker %s\n' "$(memory_limit "$mode" api)" "$(memory_limit "$mode" worker)"
  printf 'Sidecar plugins: %s\n' "$(plugins_state "$mode")"
  case "$mode" in
    compose)
      compose ps
      compose_setup_status || true
      ;;
    native)
      systemctl --no-pager --full status walnutcms-api.service walnutcms-worker.service || true
      native_setup_status || true
      ;;
  esac
}

uninstall_command() {
  require_root uninstall
  refuse_pending_upgrade uninstall
  local mode
  mode="$(detect_existing_mode || true)"
  [[ -n "$mode" ]] || die "no WalnutCMS installation was found"
  confirm "Stop and remove WalnutCMS services? Configuration, database, and state data will be preserved" || die "uninstall cancelled"
  case "$mode" in
    compose)
      persist_install_phase configured
      persist_private_value "$INSTALL_STATE_FILE" uninstalled
      compose down --remove-orphans
      warn "preserved $INSTALL_DIR, including .env and named volumes; rerun install to restore this configuration"
      ;;
    native)
      # Legacy installations may predate install-version. Capture it before
      # removing the binary so a later reinstall cannot drift to "latest".
      selected_install_version native >/dev/null
      persist_install_phase database-ready
      persist_private_value "$INSTALL_STATE_FILE" uninstalled
      if systemctl is-enabled --quiet walnutcms-plugin-runner.service; then
        printf 'yes\n' > "$PLUGIN_SERVICES_FILE"
      else
        rm -f -- "$PLUGIN_SERVICES_FILE"
      fi
      systemctl disable --now "${NATIVE_PLUGIN_UNITS[@]}" 2>/dev/null || true
      systemctl disable --now walnutcms-api.service walnutcms-worker.service walnutcms-updater.socket walnutcms-updater.service 2>/dev/null || true
      rm -f -- /etc/systemd/system/walnutcms-plugin-runner.service /etc/systemd/system/walnutcms-plugin-egress.service
      rm -f -- /etc/systemd/system/walnutcms-api.service /etc/systemd/system/walnutcms-worker.service /etc/systemd/system/walnutcms-migrate.service /etc/systemd/system/walnutcms-updater.service /etc/systemd/system/walnutcms-updater.socket "$BIN_PATH" "$CONTROLLER_BIN_PATH" "$UPDATER_INSTALLER_PATH"
      systemctl daemon-reload
      warn "preserved $ENV_FILE, $STATE_DIR, PostgreSQL, and Caddy; rerun install to restore this configuration"
      ;;
  esac
}

main() {
  local command="${1:-install}"
  [[ "$command" != -h && "$command" != --help ]] || { usage; exit 0; }
  require_root "$command"
  case "$command" in
    install|upgrade|repair|uninstall|sync-deploy|plugins) acquire_install_lock ;;
  esac
  case "$command" in
    install) install_command ;;
    upgrade) upgrade_command ;;
    repair) repair_command ;;
    status) status_command ;;
    uninstall) uninstall_command ;;
    sync-deploy) sync_deploy_command ;;
    plugins) plugins_command "${2:-}" ;;
    reset-password) reset_password_command "${2:-}" ;;
    *) usage; die "unknown command: $command" ;;
  esac
}

if [[ "$piped" == true || "${BASH_SOURCE[0]:-}" == "$0" ]]; then
  main "$@"
fi
