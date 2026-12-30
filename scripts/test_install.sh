#!/usr/bin/env bash
set -Eeuo pipefail

script_dir="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)"
test_root="$(mktemp -d -t walnutcms-installer-test.XXXXXXXX)"
trap 'rm -rf -- "$test_root"' EXIT

export WALNUTCMS_INSTALL_DIR="$test_root/install"
export WALNUTCMS_CONFIG_DIR="$test_root/config"
export WALNUTCMS_STATE_DIR="$test_root/state"
export WALNUTCMS_VERSION="v9.8.7"
export WALNUTCMS_INSTALL_LOCK_PATH="$test_root/install.lock"
export WALNUTCMS_SWAP_FILE="$test_root/swapfile"
export WALNUTCMS_FSTAB_PATH="$test_root/fstab"

# The installer path is resolved from this script at runtime.
# shellcheck disable=SC1091
source "$script_dir/install.sh"

maintenance_release_signal="$test_root/maintenance-release-signal"
printf '.' > "$test_root/maintenance-release-acknowledgement"
(
  exec 8>"$maintenance_release_signal"
  exec 9<"$test_root/maintenance-release-acknowledgement"
  WALNUTCMS_UPGRADE_INITIATOR=update-agent WALNUTCMS_MAINTENANCE_HELD=1 \
    WALNUTCMS_MAINTENANCE_RELEASE_FD=8 WALNUTCMS_MAINTENANCE_ACK_FD=9 \
    release_agent_maintenance
) || die "signaling the update agent to release maintenance failed"
[[ "$(cat "$maintenance_release_signal")" == "." ]] \
  || die "the installer did not signal the update agent after migration"

(
  exec 8>"$maintenance_release_signal"
  exec 9<"$test_root/maintenance-release-acknowledgement"
  WALNUTCMS_UPGRADE_INITIATOR=update-agent WALNUTCMS_MAINTENANCE_HELD=0 \
    WALNUTCMS_MAINTENANCE_RELEASE_FD=8 WALNUTCMS_MAINTENANCE_ACK_FD=9 \
    release_agent_maintenance
) || die "post-migration resume could not complete the handoff without a drain"

(
  acquire_install_lock
  if flock --exclusive --nonblock "$INSTALL_LOCK_PATH" true; then
    die "a second installer acquired the host-wide lock"
  fi
) || die "serializing installer entry points failed"

(
  exec 8>"$INSTALL_LOCK_PATH"
  flock --exclusive 8
  WALNUTCMS_INSTALL_LOCK_FD=8 acquire_install_lock
) || die "accepting the update agent's inherited installer lock failed"

native_unit_calls="$test_root/native-unit-calls"
: > "$native_unit_calls"
(
  tmp_dir="$test_root/native-unit-bundle"
  # shellcheck disable=SC2317,SC2329
  ensure_updater_access_group() { :; }
  # shellcheck disable=SC2317,SC2329
  ensure_native_plugin_runner() { printf 'plugin-runner-account\n' >> "$native_unit_calls"; }
  # shellcheck disable=SC2317,SC2329
  install() { printf 'install %s\n' "$*" >> "$native_unit_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_file_atomic() { printf 'atomic %s\n' "$*" >> "$native_unit_calls"; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_unit_calls"; }
  install_native_units
) || die "installing native units failed"
grep -q '^systemctl enable walnutcms-updater.socket walnutcms-updater.service$' "$native_unit_calls" \
  || die "native updater units were not enabled"
if ! {
  grep -q 'walnutcms-plugin-runner.service /etc/systemd/system/walnutcms-plugin-runner.service$' "$native_unit_calls" \
    && grep -q 'walnutcms-plugin-egress.service /etc/systemd/system/walnutcms-plugin-egress.service$' "$native_unit_calls" \
    && grep -q '^plugin-runner-account$' "$native_unit_calls"
}; then
  die "native plugin runner units and account were not installed"
fi
if grep -Eq -- '--now|^systemctl start walnutcms-updater' "$native_unit_calls"; then
  die "installing native units started the updater before the caller completed"
fi

# The installer never turns the plugin services on or off by itself. It only
# moves the ones that are on to the new release.
plugin_service_calls="$test_root/plugin-service-calls"
: > "$plugin_service_calls"
(
  # shellcheck disable=SC2317,SC2329
  systemctl() {
    printf 'systemctl %s\n' "$*" >> "$plugin_service_calls"
    [[ "$*" != "is-enabled --quiet walnutcms-plugin-runner.service" ]]
  }
  restart_native_plugin_services
) || die "restarting the plugin services failed"
if grep -Eq '^systemctl (enable|disable)' "$plugin_service_calls"; then
  die "an installer run changed whether the plugin services are on"
fi
grep -q '^systemctl restart walnutcms-plugin-egress.service$' "$plugin_service_calls" \
  || die "an installer run did not restart the enabled plugin egress service"

# Memory limits are a share of the server's memory, with enough to start.
for expected in '983 245 589' '460 192 276' '7950 1987 4770'; do
  read -r memory_mb api_mb worker_mb <<<"$expected"
  (
    # shellcheck disable=SC2317,SC2329
    meminfo_mb() { printf '%s' "$memory_mb"; }
    [[ "$(process_memory_mb api) $(process_memory_mb worker)" == "$api_mb $worker_mb" ]]
  ) || die "wrong memory limits for a server with $memory_mb MB"
done
(
  # shellcheck disable=SC2317,SC2329
  meminfo_mb() { :; }
  if process_memory_mb api; then die "a limit was set without knowing the server's memory"; fi
) || die "an unknown amount of memory was not handled"

# A swap file is offered only where it helps and fits, and never made without
# an answer from a terminal.
swap_calls="$test_root/swap-calls"
offer_swap() {
  local memory_mb="$1" swap_mb="$2" disk_mb="$3" terminal="$4" reply="$5"
  : > "$swap_calls"
  (
    # shellcheck disable=SC2317,SC2329
    meminfo_mb() { if [[ "$1" == SwapTotal ]]; then printf '%s' "$swap_mb"; else printf '%s' "$memory_mb"; fi; }
    # shellcheck disable=SC2317,SC2329
    df() { printf 'Filesystem 1M-blocks Used Available\n/dev/vda1 25000 5000 %s\n' "$disk_mb"; }
    # shellcheck disable=SC2317,SC2329
    prompt_input() { printf '%s' "$terminal"; }
    # shellcheck disable=SC2034,SC2317,SC2329
    prompt() { answer="$reply"; }
    # shellcheck disable=SC2317,SC2329
    create_swap_file() { printf 'created\n' >> "$swap_calls"; }
    prepare_server_memory
  ) > "$test_root/swap-output" 2>&1 || die "preparing the server's memory failed"
}
for reply in yes Y; do
  offer_swap 983 0 20000 /dev/tty "$reply"
  grep -q '^created$' "$swap_calls" || die "a swap file accepted with $reply was not created"
done
while read -r description arguments; do
  read -r -a arguments <<<"$arguments"
  [[ "${arguments[3]}" != none ]] || arguments[3]=""
  offer_swap "${arguments[@]}"
  [[ ! -s "$swap_calls" ]] || die "a swap file was created: $description"
done <<'EOF'
declined 983 0 20000 /dev/tty no
already-has-swap 983 512 20000 /dev/tty yes
enough-memory 1970 0 20000 /dev/tty yes
disk-almost-full 983 0 2000 /dev/tty yes
no-terminal 983 0 20000 none yes
EOF
offer_swap 460 1024 20000 /dev/tty yes
grep -q 'needs at least 1 GB' "$test_root/swap-output" || die "a server that is too small got no warning"

# Every start mounts the swap file, once, also when an earlier one was deleted
# and its entry stayed.
for fstab_before in '/dev/vda1 / ext4 defaults 0 1' "$SWAP_FILE swap swap defaults 0 0"; do
  printf '%s\n' "$fstab_before" > "$FSTAB_PATH"
  (
    # shellcheck disable=SC2317,SC2329
    dd() { : > "$SWAP_FILE"; }
    # shellcheck disable=SC2317,SC2329
    mkswap() { :; }
    # shellcheck disable=SC2317,SC2329
    swapon() { :; }
    create_swap_file
  ) || die "creating a swap file failed"
  [[ "$(grep -c "^$SWAP_FILE " "$FSTAB_PATH")" == 1 ]] || die "the swap file is not listed once: $(cat "$FSTAB_PATH")"
  rm -f -- "$SWAP_FILE"
done

# New installations choose plugins themselves. Installations from releases
# whose plugin services always ran keep them.
compose_env="$INSTALL_DIR/.env"
mkdir -p "$INSTALL_DIR"
tmp_dir="$test_root/compose-bundle"
mkdir -p "$tmp_dir/deploy"
cp "$script_dir"/../deploy/compose/compose*.yml "$script_dir/../deploy/compose/Caddyfile" "$tmp_dir/deploy/"
upgrade_compose_env() {
  printf '%s\n' "$1" > "$INSTALL_DIR/compose.yml"
  printf '%s' "$2" > "$compose_env"
  (
    # shellcheck disable=SC2317,SC2329
    meminfo_mb() { printf 983; }
    install_compose_manifests
  ) || die "installing the Compose manifests failed"
}
upgrade_compose_env 'services: {}' "PLUGIN_RUNNER_SECRET='kept'"
[[ "$(read_compose_env_value COMPOSE_PROFILES)" == plugins ]] || die "an upgrade stopped the plugin services"
[[ "$(read_compose_env_value PLUGIN_RUNNER_SECRET)" == kept ]] || die "an upgrade changed the runner secret"
[[ "$(read_compose_env_value WALNUTCMS_API_MEMORY) $(read_compose_env_value WALNUTCMS_WORKER_MEMORY)" == "245m 589m" ]] \
  || die "an upgrade did not set the memory limits"
[[ "$(stat -c '%a' "$compose_env")" == 600 ]] || die "an upgrade exposed the environment file"
upgrade_compose_env 'services: {}' $'COMPOSE_PROFILES=mail\nWALNUTCMS_API_MEMORY=400m\n'
[[ "$(read_compose_env_value COMPOSE_PROFILES)" == mail,plugins ]] || die "an upgrade dropped another profile"
[[ "$(read_compose_env_value WALNUTCMS_API_MEMORY)" == 400m ]] || die "an upgrade replaced a chosen memory limit"
upgrade_compose_env "$(cat "$tmp_dir/deploy/compose.yml")" $'COMPOSE_PROFILES=\n'
[[ -z "$(read_compose_env_value COMPOSE_PROFILES)" ]] || die "an upgrade turned the plugin services on"

persist_private_value "$MODE_FILE" compose
plugin_switch_calls="$test_root/plugin-switch-calls"
switch_compose_plugins() {
  : > "$plugin_switch_calls"
  (
    # shellcheck disable=SC2317,SC2329
    compose() { printf '%s %s\n' "${COMPOSE_PROFILES:-}" "$*" >> "$plugin_switch_calls"; }
    plugins_command "$1"
  ) >/dev/null || die "turning plugins $1 failed"
}
set_compose_env_value COMPOSE_PROFILES mail
[[ "$(plugins_state compose)" == off ]] || die "plugins were not reported as off"
switch_compose_plugins on
[[ "$(read_compose_env_value COMPOSE_PROFILES)" == mail,plugins && "$(plugins_state compose)" == on ]] \
  || die "turning plugins on was not recorded"
grep -q '^ up -d --no-deps plugin-egress plugin-runner$' "$plugin_switch_calls" || die "the plugin services were not started"
switch_compose_plugins off
[[ "$(read_compose_env_value COMPOSE_PROFILES)" == mail ]] || die "turning plugins off was not recorded"
grep -q '^plugins rm --stop --force plugin-egress plugin-runner$' "$plugin_switch_calls" || die "the plugin services were not stopped"
if (plugins_command maybe) >/dev/null 2>&1; then die "an unknown plugin state was accepted"; fi

# Compose ignores spaces around the names of profiles.
set_compose_env_value COMPOSE_PROFILES 'mail, plugins'
[[ "$(plugins_state compose)" == on ]] || die "a profile after a space was not recognized"
switch_compose_plugins off
[[ "$(read_compose_env_value COMPOSE_PROFILES)" == mail ]] || die "a profile after a space was not turned off"

# Services that do not start are off again, and services that were on stay on.
while read -r profiles_before removed; do
  set_compose_env_value COMPOSE_PROFILES "$profiles_before"
  : > "$plugin_switch_calls"
  if (
    # shellcheck disable=SC2317,SC2329
    compose() { printf '%s\n' "$*" >> "$plugin_switch_calls"; [[ "$1" != up ]]; }
    plugins_command on
  ) >/dev/null 2>&1; then die "plugin services that did not start were reported as on"; fi
  [[ "$(read_compose_env_value COMPOSE_PROFILES)" == "$profiles_before" ]] || die "a failed start changed the profiles"
  [[ "$(grep -c '^rm ' "$plugin_switch_calls" || true)" == "$removed" ]] || die "wrong cleanup after a failed start"
done <<'EOF'
mail 1
mail,plugins 0
EOF
for before in off on; do
  : > "$plugin_switch_calls"
  if (
    # shellcheck disable=SC2317,SC2329
    detect_existing_mode() { printf native; }
    # shellcheck disable=SC2317,SC2329
    systemctl() {
      printf '%s\n' "$*" >> "$plugin_switch_calls"
      case "$1" in
        is-enabled) [[ "$before" == on ]] ;;
        enable) return 1 ;;
      esac
    }
    plugins_command on
  ) >/dev/null 2>&1; then die "native plugin services that did not start were reported as on"; fi
  disabled="$(grep -c '^disable --now walnutcms-plugin-egress.service walnutcms-plugin-runner.service$' "$plugin_switch_calls" || true)"
  [[ "$before:$disabled" == off:1 || "$before:$disabled" == on:0 ]] || die "wrong native cleanup after a failed start: $before"
done

(
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*"; }
  set_compose_env_value WALNUTCMS_VERSION v1.0.0-beta.1
  if (reset_password_command owner@example.com) >/dev/null 2>&1; then
    die "a release without the command was asked to reset a password"
  fi
  set_compose_env_value WALNUTCMS_VERSION v9.8.7
  [[ "$(reset_password_command owner@example.com)" == "run --rm -T --no-deps api user reset-password owner@example.com" ]] \
    || die "the password reset link was not requested"
) || die "requesting a password reset link failed"
tmp_dir=""
rm -rf -- "$INSTALL_DIR" "$MODE_FILE"

native_updater_calls="$test_root/native-updater-calls"
: > "$native_updater_calls"
(
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_updater_calls"; }
  # shellcheck disable=SC2317,SC2329
  secure_updater_socket() { :; }
  start_native_updater
) || die "refreshing the updater after operator maintenance failed"
grep -q '^systemctl restart walnutcms-updater.socket walnutcms-updater.service$' "$native_updater_calls" \
  || die "operator maintenance did not restart the installed updater"

: > "$native_updater_calls"
(
  export WALNUTCMS_UPGRADE_INITIATOR=update-agent
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_updater_calls"; }
  # shellcheck disable=SC2317,SC2329
  secure_updater_socket() { :; }
  start_native_updater
) || die "preserving the active update agent failed"
grep -q '^systemctl start walnutcms-updater.socket walnutcms-updater.service$' "$native_updater_calls" \
  || die "agent-initiated maintenance tried to restart its own service"

atomic_source="$test_root/atomic-source"
atomic_destination="$test_root/atomic-destination"
printf 'new-runtime\n' > "$atomic_source"
printf 'old-runtime\n' > "$atomic_destination"
install_file_atomic "$atomic_source" "$atomic_destination" 0755 \
  || die "atomic runtime installation failed"
[[ "$(cat "$atomic_destination")" == new-runtime ]] \
  || die "atomic runtime installation did not replace the destination"
[[ -x "$atomic_destination" ]] \
  || die "atomic runtime installation did not apply the requested mode"

# The single-quoted program is evaluated by the nested Bash process.
# shellcheck disable=SC2016
env -u WALNUTCMS_VERSION bash -c 'source "$1"' _ "$script_dir/install.sh" \
  || die "sourcing the installer without temporary state returned an error"

[[ "$(resolve_compose_version)" == "v9.8.7" ]] \
  || die "explicit Compose version was not resolved"
[[ "$(WALNUTCMS_VERSION=9.8.7-beta.1 resolve_compose_version)" == "v9.8.7-beta.1" ]] \
  || die "a version without its v was not resolved"
select_release_base "v9.8.7"
active_release_base="${active_release_base:-}"
[[ "$active_release_base" == "https://updates.walnutcms.com/releases/v9.8.7" ]] \
  || die "explicit version did not select its release files"

# Resolves the newest version against a release service described by
# "<channel>=<status>:<body>" arguments. The program is evaluated by the
# nested Bash process.
resolve_from_service() {
  local channel="$1" installed="$2"
  shift 2
  # shellcheck disable=SC2016
  env -u WALNUTCMS_VERSION WALNUTCMS_CHANNEL="$channel" bash -c '
    source "$1"; installed="$2"; shift 2
    curl() {
      local url="${*: -1}" entry channel
      for entry in "${responses[@]}"; do
        channel="${entry%%=*}"; entry="${entry#*=}"
        if [[ "$url" == "https://updates.walnutcms.com/v1/$channel/update.json" ]]; then
          [[ "${entry%%:*}" != 000 ]] || return 7
          printf "%s\n%s" "${entry#*:}" "${entry%%:*}"
          return
        fi
      done
      return 6
    }
    responses=("$@")
    resolve_compose_version "$installed"' _ "$script_dir/install.sh" "$installed" "$@" 2>/dev/null
}
[[ "$(resolve_from_service "" "" 'stable=200:{"version":"v2.0.0"}' 'beta=200:{"version":"v2.1.0-beta.1"}')" == v2.0.0 ]] \
  || die "the stable channel did not select the newest stable release"
[[ "$(resolve_from_service beta "" 'stable=200:{"version":"v2.0.0"}' 'beta=200:{"version":"v2.1.0-beta.1"}')" == v2.1.0-beta.1 ]] \
  || die "the beta channel did not select the newest beta"
[[ "$(resolve_from_service "" "" 'stable=404:missing' 'beta=200:{"version":"v1.0.0-beta.1"}')" == v1.0.0-beta.1 ]] \
  || die "the newest beta was not used before the first stable release"
for failure in 'stable=503:down' 'stable=000:' 'stable=200:<html>' 'stable=200:{"version":"../evil"}'; do
  if resolve_from_service "" "" "$failure" 'beta=200:{"version":"v1.0.0-beta.1"}' >/dev/null; then
    die "an unusable stable pointer ($failure) was accepted or replaced by a beta"
  fi
done
[[ "$(resolve_from_service "" v2.1.0-beta.1 'stable=200:{"version":"v2.0.0"}' 'beta=200:{"version":"v2.1.0-beta.2"}')" == v2.1.0-beta.2 ]] \
  || die "upgrading a beta installation selected an older stable release"
[[ "$(resolve_from_service "" v2.0.0 'stable=200:{"version":"v2.0.1"}' 'beta=200:{"version":"v2.1.0-beta.2"}')" == v2.0.1 ]] \
  || die "upgrading a stable installation selected a beta"
[[ "$(resolve_from_service Beta "" 'beta=200:{"version":"v2.1.0-beta.2"}')" == v2.1.0-beta.2 ]] \
  || die "a capitalized release channel was refused"
for refused in "v1.0.0|stable=404:missing" 'v1.0.0|stable=200:{"version":"v2.0.0-beta.1"}' \
  'v1.0.10|stable=200:{"version":"v1.0.9"}'; do
  if resolve_from_service "" "${refused%%|*}" "${refused#*|}" 'beta=200:{"version":"v2.0.0-beta.1"}' >/dev/null; then
    die "upgrading a stable installation accepted: $refused"
  fi
done
if resolve_from_service stable v2.1.0-beta.10 'stable=200:{"version":"v2.0.0"}' >/dev/null; then
  die "leaving the beta channel selected an older stable release"
fi
[[ "$(resolve_from_service "" v2.1.0-rc.1 'beta=200:{"version":"v2.1.0"}')" == v2.1.0 ]] \
  || die "a stable release was not newer than its release candidate"
[[ "$(resolve_from_service "" custom 'stable=200:{"version":"v2.0.0"}')" == v2.0.0 ]] \
  || die "an installation with a custom image tag could not be upgraded"
if resolve_from_service nightly "" 'stable=200:{"version":"v2.0.0"}' >/dev/null; then
  die "an unknown release channel was accepted"
fi

# The documented one-line install pipes the script into bash.
piped_help="$(bash -s -- --help < "$script_dir/install.sh")" \
  || die "the installer does not run when piped into bash"
grep -q '^Usage: install.sh' <<<"$piped_help" \
  || die "the piped installer did not run its command"

# Answers the installer's questions on a real terminal, under a parent that
# behaves like sudo-rs: the piped installer starts in the background, and when
# reading the terminal stops it, only its first process is resumed.
cat > "$test_root/terminal.py" <<'EOF'
import os, pty, select, signal, sys, time

script, steps = sys.argv[1], [step.split("=", 1) for step in sys.argv[2:]]
monitor, terminal = pty.fork()
if monitor == 0:
    signal.signal(signal.SIGTTIN, signal.SIG_IGN)
    signal.signal(signal.SIGTTOU, signal.SIG_IGN)
    command = os.fork()
    if command == 0:
        os.setpgid(0, 0)
        signal.signal(signal.SIGTTIN, signal.SIG_DFL)
        signal.signal(signal.SIGTTOU, signal.SIG_DFL)
        source = os.open(script, os.O_RDONLY)
        read_end, write_end = os.pipe()
        os.write(write_end, os.read(source, 65536))
        os.close(write_end)
        os.dup2(read_end, 0)
        os.execvp("bash", ["bash"])
    while True:
        _, status = os.waitpid(command, os.WUNTRACED)
        if not os.WIFSTOPPED(status):
            os._exit(os.waitstatus_to_exitcode(status) & 0xFF)
        os.tcsetpgrp(1, command)
        os.kill(command, signal.SIGCONT)

output, deadline = "", time.time() + 20
while time.time() < deadline:
    if select.select([terminal], [], [], 0.1)[0]:
        try:
            output += os.read(terminal, 4096).decode()
        except OSError:
            break
    if steps and steps[0][0] in output:
        os.write(terminal, steps.pop(0)[1].encode() + b"\r")
else:
    sys.exit("the installer is still waiting for an answer: " + repr(output))
print(output.replace("\r", ""))
EOF
cat > "$test_root/questions.sh" <<EOF
source "$script_dir/install.sh"
piped=true
prompt "First" "one"
first="\$answer"
prompt_secret "Secret"
secret="\$answer"
choose "Mode" compose compose native
mode="\$answer"
configure_public_url
if confirm "Sure"; then printf 'answers=%s,%s,%s,%s,%s\n' "\$first" "\$secret" "\$mode" "\$app_url" "\$site_address"; fi
EOF
answers="$(python3 "$test_root/terminal.py" "$test_root/questions.sh" 'First [one]: =' 'Secret: =hidden' \
  'Mode [C/n]: =x' 'Mode [C/n]: =N' 'example.com: =http://203.0.113.9' 'example.com: =cms.test' 'Sure [y/N]: =Y')" \
  || die "a piped installer did not receive the answers typed into the terminal"
grep -q '^answers=one,hidden,native,https://cms.test,cms.test$' <<<"$answers" \
  || die "the piped installer read the wrong answers: $answers"
grep -q 'http:// works only for localhost' <<<"$answers" \
  || die "an unusable public URL was not explained"
grep -q 'enter c for compose or n for native' <<<"$answers" \
  || die "an unknown answer was not explained"

# Runs a command that asks questions, answers them with the given replies, and
# prints the variable named first.
answer_with() (
  local result="$1" command="$2"
  shift 2
  replies=("$@")
  # shellcheck disable=SC2034,SC2317,SC2329
  prompt() {
    ((${#replies[@]} > 0)) || die "asked again: $1"
    answer="${replies[0]:-${2:-}}"
    replies=("${replies[@]:1}")
  }
  # shellcheck disable=SC2317,SC2329
  prompt_secret() { prompt "$1"; }
  # shellcheck disable=SC2317,SC2329
  random_hex() { printf random; }
  $command 2>/dev/null || true
  printf '%s' "${!result}"
)
for reply in '=compose' 'c=compose' 'C=compose' 'Compose=compose' 'n=native' 'N=native' 'NATIVE=native'; do
  [[ "$(answer_with answer 'choose Mode compose compose native' "${reply%%=*}")" == "${reply#*=}" ]] \
    || die "the deployment mode was misread: $reply"
done
[[ "$(answer_with answer 'choose Mode compose compose native' x no native)" == native ]] \
  || die "an unknown deployment mode was not asked again"
for reply in y=yes Y=yes yes=yes Yes=yes =no n=no N=no No=no; do
  [[ "$(answer_with answer 'confirm Sure' "${reply%%=*}")" == "${reply#*=}" ]] \
    || die "a confirmation was misread: $reply"
done
[[ "$(answer_with database_url 'configure_database bundled postgres' '')" \
  == 'postgres://walnutcms:random@postgres:5432/walnutcms?sslmode=disable' ]] \
  || die "the bundled database was not selected"
[[ "$(answer_with database_url 'configure_database local 127.0.0.1' L)" \
  == 'postgres://walnutcms:random@127.0.0.1:5432/walnutcms?sslmode=disable' ]] \
  || die "the local database was not selected"
[[ "$(answer_with database_url 'configure_database bundled postgres' E '' db.example.com postgresql://db.example.com/cms)" \
  == postgresql://db.example.com/cms ]] || die "an unusable database URL was not asked again"
[[ "$(answer_with app_url configure_public_url '' y https://cms.example.com/path cms.example.com)" == https://cms.example.com ]] \
  || die "an unusable domain was not asked again"

while read -r typed expected; do
  [[ "$(public_url_for "$typed")" == "$expected" ]] || die "wrong public URL for $typed: $(public_url_for "$typed")"
  public_url_is_valid "$expected" || die "the public URL for $typed is not usable"
done <<'EOF'
cms.example.com https://cms.example.com
CMS.Example.com/ https://cms.example.com/
cms.example.com:8443 https://cms.example.com:8443
203.0.113.9 https://203.0.113.9
https://cms.example.com https://cms.example.com
HTTPS://CMS.example.com https://cms.example.com
localhost http://localhost
localhost:8080 http://localhost:8080
https://localhost https://localhost
http://127.0.0.1 http://127.0.0.1
EOF
for typed in '' y cms https:cms.example.com https//cms.example.com cms.example.com/path user@cms.example.com \
  http://cms.example.com ftp://cms.example.com 'cms example.com'; do
  if public_url_is_valid "$(public_url_for "$typed")"; then
    die "an unusable domain was accepted: $typed"
  fi
done

for url in https://cms.example.com https://cms.example.com/ https://cms.example.com:8443 https://203.0.113.9 \
  http://localhost http://localhost:8080/ http://127.0.0.1 'http://[::1]:8080'; do
  public_url_is_valid "$url" || die "a usable public URL was refused: $url"
done
for url in '' cms.example.com http://cms.example.com http://203.0.113.9 http://localhost.example.com \
  https:// https://cms.example.com/path https://user@cms.example.com 'https://cms.example.com?x=1' ftp://cms.example.com; do
  if public_url_is_valid "$url"; then
    die "an unusable public URL was accepted: $url"
  fi
done
[[ "$(site_address_for https://cms.example.com/) $(site_address_for http://localhost/)" == "cms.example.com http://localhost" ]] \
  || die "the Caddy site address was not derived from the public URL"

# Runs ensure_docker on a host described by its arguments: what is installed,
# and the "package=version" pairs that apt offers. Prints the apt installs.
ensure_docker_on() (
  installed=" $1 "
  shift
  offers=("$@")
  # shellcheck disable=SC2317,SC2329
  command() { [[ "$2" != docker || "$installed" == *" docker "* ]]; }
  # shellcheck disable=SC2317,SC2329
  docker() {
    case "$1" in
      compose) [[ "$installed" == *" compose "* ]] ;;
      info) [[ "$installed" == *" running "* ]] ;;
    esac
  }
  # shellcheck disable=SC2317,SC2329
  is_debian_family() { [[ "$installed" != *" other "* ]]; }
  # shellcheck disable=SC2317,SC2329
  docker_repository_suite() { printf 'ubuntu noble'; }
  # shellcheck disable=SC2317,SC2329
  apt_update() { :; }
  # shellcheck disable=SC2317,SC2329
  apt_candidate() {
    local offer
    for offer in "${offers[@]}"; do
      [[ "${offer%%=*}" != "$1" ]] || printf '%s' "${offer#*=}"
    done
  }
  # shellcheck disable=SC2317,SC2329
  dpkg() { [[ "${2%%.*}" -ge "$4" ]]; }
  # shellcheck disable=SC2317,SC2329
  download() { [[ "$installed" != *" unsupported "* ]]; }
  # shellcheck disable=SC2317,SC2329
  add_apt_source() { printf 'source %s\n' "$3"; }
  # shellcheck disable=SC2317,SC2329
  apt_get() { printf 'apt %s\n' "$*"; installed+="docker compose running "; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { :; }
  ensure_docker 2>/dev/null
)
[[ -z "$(ensure_docker_on "docker compose running")" ]] || die "an existing Docker was changed"
fresh_docker="$(ensure_docker_on "")" || die "Docker was not installed on a new server"
grep -q '^source https://download.docker.com/linux/ubuntu noble stable$' <<<"$fresh_docker" \
  || die "Docker's package repository was not added"
grep -q '^apt install -y --no-remove docker-ce docker-ce-cli containerd.io docker-compose-plugin$' <<<"$fresh_docker" \
  || die "Docker and Compose were not installed together"
if ensure_docker_on "" docker-ce=5.29 | grep -q '^source'; then
  die "Docker's package repository was added twice"
fi
[[ "$(ensure_docker_on "docker running" docker-compose=1.29.2 docker-compose-v2=2.40.3 | grep ^apt)" == *" docker-compose-v2" ]] \
  || die "Compose v2 was not added to an existing Docker"
for unusable in "other" "unsupported" "docker other running" "docker running" "docker compose"; do
  if ensure_docker_on "$unusable" docker-compose=1.29.2 >/dev/null; then
    die "the installer continued without a working Docker: $unusable"
  fi
done

mkdir -p "$CONFIG_DIR"
printf '%s\n' \
  'DATABASE_URL="postgres://example"' \
  'PROCESS_ROLE="api"' \
  'INSTANCE_ID="host-api"' \
  'JWT_SECRET="keep-me"' > "$ENV_FILE"
sanitize_native_shared_env
! grep -Eq '^(PROCESS_ROLE|INSTANCE_ID)=' "$ENV_FILE" \
  || die "native process-specific environment values were not removed"
grep -q '^JWT_SECRET="keep-me"$' "$ENV_FILE" \
  || die "native environment sanitization removed an unrelated secret"
grep -q '^WALNUTCMS_INSTALLATION_MODE="native"$' "$ENV_FILE" \
  || die "native environment sanitization did not record its managed mode"

# Invoked indirectly by native_command.
# shellcheck disable=SC2317,SC2329
runuser() { printf '%s\n' "$@"; }
native_arguments="$(native_command setup status --json)"
! grep -q '^PROCESS_ROLE=' <<<"$native_arguments" \
  || die "native command exported an absent PROCESS_ROLE"
! grep -q '^INSTANCE_ID=' <<<"$native_arguments" \
  || die "native command exported an absent INSTANCE_ID"
grep -q '^JWT_SECRET=keep-me$' <<<"$native_arguments" \
  || die "native command omitted a configured environment value"
unset -f runuser

legacy_proxy_env_backup="$test_root/native-env-before-proxy-migration"
cp -- "$ENV_FILE" "$legacy_proxy_env_backup"
printf '%s\n' \
  'DATABASE_URL="postgres://example"' \
  'TRUST_PROXY_HEADERS="true"' > "$ENV_FILE"
migrate_legacy_proxy_trust_env
grep -q '^TRUSTED_PROXY_HOPS="1"$' "$ENV_FILE" \
  || die "legacy native proxy trust was not migrated to one trusted hop"
[[ "$(grep -c '^TRUSTED_PROXY_HOPS=' "$ENV_FILE")" == "1" ]] \
  || die "native proxy-trust migration wrote duplicate settings"
migrate_legacy_proxy_trust_env
[[ "$(grep -c '^TRUSTED_PROXY_HOPS=' "$ENV_FILE")" == "1" ]] \
  || die "native proxy-trust migration was not idempotent"
cp -- "$legacy_proxy_env_backup" "$ENV_FILE"

mkdir -p "$INSTALL_DIR"
printf '%s\n' \
  "WALNUTCMS_IMAGE='ghcr.io/example/walnutcms'" \
  "WALNUTCMS_VERSION='v1.0.0'" \
  "WALNUTCMS_UPDATER_VERSION='v1.1.0'" \
  "JWT_SECRET='preserve-me'" > "$INSTALL_DIR/.env"

persist_compose_version "v9.8.7"

[[ "$(grep -c '^WALNUTCMS_VERSION=' "$INSTALL_DIR/.env")" == "1" ]] \
  || die "persisted Compose environment contains duplicate version entries"
grep -q "^WALNUTCMS_VERSION='v9.8.7'$" "$INSTALL_DIR/.env" \
  || die "target Compose version was not persisted"
grep -q "^JWT_SECRET='preserve-me'$" "$INSTALL_DIR/.env" \
  || die "persisting the Compose version changed another environment value"
! grep -q '^WALNUTCMS_UPDATER_VERSION=' "$INSTALL_DIR/.env" \
  || die "the installer left the updater on the release it had before a rollback"
[[ "$(stat -c '%a' "$INSTALL_DIR/.env")" == "600" ]] \
  || die "persisted Compose environment does not have mode 0600"

if (validate_compose_version 'invalid/tag') >/dev/null 2>&1; then
  die "invalid Compose image tag was accepted"
fi

[[ "$(postgres_release_code 'pg_dump (PostgreSQL) 17.6')" == "1700" ]] \
  || die "PostgreSQL 17 client release was parsed incorrectly"
[[ "$(postgres_release_code 'pg_dump (PostgreSQL) 9.6.24')" == "906" ]] \
  || die "PostgreSQL 9.6 client release was parsed incorrectly"

# libpq reads a URL from --dbname, but takes PGDATABASE for a plain name.
psql_arguments="$(
  # Invoked indirectly by psql_url.
  # shellcheck disable=SC2317,SC2329
  psql() { printf '%s\n' "PGPASSWORD=$PGPASSWORD" "PGDATABASE=${PGDATABASE:-}" "$@"; }
  psql_url 'postgres://cms:p%40ss%25\n@db.example.com:5433/cms?sslmode=require' --tuples-only
)"
[[ "$psql_arguments" == $'PGPASSWORD=p@ss%\\n\nPGDATABASE=\n--no-psqlrc\n--dbname=postgres://cms@db.example.com:5433/cms?sslmode=require\n--tuples-only' ]] \
  || die "psql did not get the database URL with its password kept apart: $psql_arguments"
[[ "$(
  # shellcheck disable=SC2317,SC2329
  psql() { printf '%s|%s' "$PGPASSWORD" "$2"; }
  psql_url 'postgres://cms@db.example.com/cms'
)" == '|--dbname=postgres://cms@db.example.com/cms' ]] \
  || die "psql did not get a database URL without a password unchanged"

(
  # Invoked indirectly by validate_postgres_client_compatibility.
  # shellcheck disable=SC2317,SC2329
  psql() { printf '170006\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_dump() { printf 'pg_dump (PostgreSQL) 17.6\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_restore() { printf 'pg_restore (PostgreSQL) 18.1\n'; }
  validate_postgres_client_compatibility 'postgres://example'
) || die "compatible PostgreSQL clients were rejected"

if (
  # Invoked indirectly by validate_postgres_client_compatibility.
  # shellcheck disable=SC2317,SC2329
  psql() { printf '170006\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_dump() { printf 'pg_dump (PostgreSQL) 15.13\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_restore() { printf 'pg_restore (PostgreSQL) 17.6\n'; }
  validate_postgres_client_compatibility 'postgres://example'
) 2>/dev/null; then
  die "a PostgreSQL client older than the server was accepted"
fi

if (
  # Invoked indirectly by validate_postgres_client_compatibility.
  # shellcheck disable=SC2317,SC2329
  psql() { printf '170006\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_dump() { printf 'pg_dump (PostgreSQL) 17.6\n'; }
  # shellcheck disable=SC2317,SC2329
  pg_restore() { printf 'pg_restore (PostgreSQL) 15.13\n'; }
  validate_postgres_client_compatibility 'postgres://example'
) 2>/dev/null; then
  die "pg_restore older than the server was accepted"
fi

printf '%s\n' \
  "DATABASE_URL='postgres://walnutcms:old-password@postgres:5432/walnutcms?sslmode=disable'" \
  "POSTGRES_PASSWORD='old-password'" \
  "APP_ENCRYPTION_KEY='old-encryption-key'" >> "$INSTALL_DIR/.env"
printf 'compose\n' > "$MODE_FILE"
rm -f -- "$INSTALL_STATE_FILE" "$INSTALL_PHASE_FILE"
: > "$INSTALL_DIR/compose.yml"
: > "$INSTALL_DIR/compose.postgres.yml"
: > "$INSTALL_DIR/Caddyfile"
compose_env_before="$(sha256sum "$INSTALL_DIR/.env")"
compose_calls="$test_root/compose-calls"
(
  # shellcheck disable=SC2317,SC2329
  docker() { pwd; }
  cd / && [[ "$(compose ps)" == "$INSTALL_DIR" ]]
) || die "Compose does not run where COMPOSE_FILE finds an operator's own manifests"
(
  # Invoked indirectly by compose_setup_status.
  # shellcheck disable=SC2317,SC2329
  read_compose_env_value() { printf '%s' "/opt/walnutcms/compose.yml:/opt/walnutcms/compose.postgres.yml"; }
  # shellcheck disable=SC2317,SC2329
  compose() { [[ "$1" != up || " $* " == *" --no-recreate "* ]] || die "setup status can restart PostgreSQL"; }
  compose_setup_status
) || die "reading the setup status could restart PostgreSQL"
(
  # Invoked indirectly by install_command.
  # shellcheck disable=SC2317,SC2329
  compose_setup_status() { printf '{"state":"initialized"}\n'; }
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*" >> "$compose_calls"; }
  # shellcheck disable=SC2317,SC2329
  issue_compose_setup_token() { :; }
  install_command
) || die "resuming an incomplete Compose install failed"
[[ -f "$INSTALL_STATE_FILE" && -f "$INSTALL_PHASE_FILE" ]] \
  || die "Compose resume did not reconstruct interrupted install metadata"
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_env_before" ]] \
  || die "resuming a Compose install changed its environment or secrets"
[[ "$(stat -c '%a' "$INSTALL_DIR/.env")" == "600" ]] \
  || die "resuming a Compose install did not protect its environment file"
grep -q '^config --quiet$' "$compose_calls" || die "Compose resume did not validate its configuration"
grep -q '^pull$' "$compose_calls" || die "Compose resume did not pull the persisted image"
grep -q '^stop api worker$' "$compose_calls" || die "Compose resume did not stop surviving services"
grep -q '^run --rm -T migrate$' "$compose_calls" || die "Compose resume did not run idempotent migrations"
grep -q '^up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose resume did not wait for healthy services"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "awaiting-claim" ]] \
  || die "Compose resume did not persist the awaiting-claim state"
[[ "$(tr -d '[:space:]' < "$INSTALL_PHASE_FILE")" == "complete" ]] \
  || die "Compose resume did not persist its final checkpoint"
[[ "$(tr -d '[:space:]' < "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "Compose resume did not preserve its originally selected release"
[[ "$(WALNUTCMS_VERSION=v10.0.0 selected_install_version compose)" == "v9.8.7" ]] \
  || die "Compose resume replaced its selected release with a newer override"
persist_private_value "$INSTALL_VERSION_FILE" v9.0.0
[[ "$(selected_install_version compose)" == "v9.8.7" ]] \
  || die "the installer ignored a release installed from the dashboard"
persist_private_value "$INSTALL_VERSION_FILE" v9.8.7

: > "$compose_calls"
(
  # shellcheck disable=SC2317,SC2329
  compose_setup_status() { printf '{"state":"initialized"}\n'; }
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*" >> "$compose_calls"; }
  install_command
) || die "verifying a completed Compose install failed"
grep -q '^config --quiet$' "$compose_calls" || die "completed Compose resume did not verify its configuration"
grep -q '^up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "completed Compose resume did not revalidate service health"
if grep -Eq '^(pull|stop |run )' "$compose_calls"; then
  die "completed Compose phases were executed again"
fi

persist_private_value "$INSTALL_STATE_FILE" incomplete
persist_install_phase services-stopped
: > "$compose_calls"
if (
  # shellcheck disable=SC2317,SC2329
  compose_setup_status() { printf '{"state":"token_required"}\n'; }
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() {
    printf '%s\n' "$*" >> "$compose_calls"
    [[ "$*" != 'run --rm -T migrate' ]]
  }
  install_command
); then
  die "a failed resumed Compose migration was reported as successful"
fi
[[ "$(tr -d '[:space:]' < "$INSTALL_PHASE_FILE")" == "services-stopped" ]] \
  || die "failed Compose migration advanced its checkpoint"
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_env_before" ]] \
  || die "failed Compose resume changed its preserved configuration"

: > "$compose_calls"
if (
  # shellcheck disable=SC2317,SC2329
  compose_setup_status() { printf '{"state":"token_required"}\n'; }
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() {
    printf '%s\n' "$*" >> "$compose_calls"
    [[ "$*" != 'up -d --remove-orphans --wait --wait-timeout 300' ]]
  }
  # shellcheck disable=SC2317,SC2329
  issue_compose_setup_token() { :; }
  install_command
); then
  die "unhealthy services completed the resumed Compose install"
fi
grep -q '^run --rm -T migrate$' "$compose_calls" || die "Compose did not retry the interrupted migration phase"
grep -q '^up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose did not wait for services after the retried phase"
[[ "$(tr -d '[:space:]' < "$INSTALL_PHASE_FILE")" == "migrated" ]] \
  || die "unhealthy Compose services advanced the install checkpoint"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "incomplete" ]] \
  || die "unhealthy Compose services completed the installation"

: > "$compose_calls"
(
  # shellcheck disable=SC2317,SC2329
  compose_setup_status() { printf '{"state":"token_required"}\n'; }
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*" >> "$compose_calls"; }
  # shellcheck disable=SC2317,SC2329
  issue_compose_setup_token() { :; }
  install_command
) || die "retrying the healthy Compose services failed"
grep -q '^up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose did not retry its incomplete service phase"
if grep -q '^run --rm -T migrate$' "$compose_calls"; then
  die "Compose reran its completed migration after a service health failure"
fi
if grep -Eq '^(pull|stop )' "$compose_calls"; then
  die "Compose reran a phase completed before interruption"
fi

: > "$compose_calls"
(
  # Invoked indirectly by uninstall_command.
  # shellcheck disable=SC2317,SC2329
  require_root() { :; }
  # shellcheck disable=SC2317,SC2329
  confirm() { return 0; }
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*" >> "$compose_calls"; }
  uninstall_command
) || die "uninstalling the Compose deployment failed"
[[ "$(tr -d '[:space:]' < "$MODE_FILE")" == "compose" ]] \
  || die "Compose uninstall removed the mode needed for a safe reinstall"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "uninstalled" ]] \
  || die "Compose uninstall did not record its preserved state"
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_env_before" ]] \
  || die "Compose uninstall changed its preserved environment"
grep -q '^down --remove-orphans$' "$compose_calls" || die "Compose uninstall did not stop its services"

: > "$compose_calls"
(
  # Invoked indirectly by install_command.
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  docker() { :; }
  # shellcheck disable=SC2317,SC2329
  compose() { printf '%s\n' "$*" >> "$compose_calls"; }
  # shellcheck disable=SC2317,SC2329
  issue_compose_setup_token() { :; }
  install_command
) || die "reinstalling a preserved Compose deployment failed"
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_env_before" ]] \
  || die "reinstalling a preserved Compose deployment changed its secrets"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "awaiting-claim" ]] \
  || die "Compose reinstall did not restore the active installation state"
grep -q '^config --quiet$' "$compose_calls" || die "Compose reinstall did not validate its configuration"
grep -q '^pull$' "$compose_calls" || die "Compose reinstall did not restore the selected image"
grep -q '^stop api worker$' "$compose_calls" || die "Compose reinstall did not stop surviving services"
grep -q '^run --rm -T migrate$' "$compose_calls" || die "Compose reinstall did not run idempotent migrations"
grep -q '^up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose reinstall did not wait for healthy services"

upgrade_dispatch_calls="$test_root/upgrade-dispatch-calls"
assert_upgrade_rejected() (
  # Invoked indirectly by upgrade_command.
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  resume_compose_upgrade() { printf 'compose\n' >> "$upgrade_dispatch_calls"; }
  # shellcheck disable=SC2317,SC2329
  resume_native_upgrade() { printf 'native\n' >> "$upgrade_dispatch_calls"; }
  upgrade_command
)

persist_private_value "$INSTALL_STATE_FILE" incomplete
persist_install_phase complete
[[ "$(detect_install_phase)" == "services-started" ]] \
  || die "incomplete final install checkpoint did not retry setup-token issuance"
[[ "$(read_private_value "$INSTALL_PHASE_FILE")" == "services-started" ]] \
  || die "setup-token recovery phase was not persisted"

printf 'compose\n' > "$MODE_FILE"
persist_private_value "$INSTALL_STATE_FILE" incomplete
persist_install_phase configured
rm -f -- "$UPGRADE_VERSION_FILE" "$UPGRADE_PHASE_FILE"
: > "$upgrade_dispatch_calls"
if assert_upgrade_rejected 2>/dev/null; then
  die "upgrade accepted an incomplete Compose installation"
fi
[[ ! -s "$upgrade_dispatch_calls" ]] \
  || die "upgrade dispatched after rejecting an incomplete installation"
[[ ! -e "$UPGRADE_VERSION_FILE" && ! -e "$UPGRADE_PHASE_FILE" ]] \
  || die "rejected incomplete installation created an upgrade checkpoint"

printf 'native\n' > "$MODE_FILE"
persist_private_value "$INSTALL_STATE_FILE" uninstalled
persist_install_phase complete
: > "$upgrade_dispatch_calls"
if assert_upgrade_rejected 2>/dev/null; then
  die "upgrade accepted an uninstalled native deployment"
fi
[[ ! -s "$upgrade_dispatch_calls" ]] \
  || die "upgrade dispatched after rejecting an uninstalled deployment"
[[ ! -e "$UPGRADE_VERSION_FILE" && ! -e "$UPGRADE_PHASE_FILE" ]] \
  || die "rejected uninstalled deployment created an upgrade checkpoint"

printf 'compose\n' > "$MODE_FILE"
persist_private_value "$INSTALL_STATE_FILE" awaiting-claim
persist_install_phase migrated
: > "$upgrade_dispatch_calls"
if assert_upgrade_rejected 2>/dev/null; then
  die "upgrade accepted an unfinished install checkpoint"
fi
[[ ! -s "$upgrade_dispatch_calls" ]] \
  || die "upgrade dispatched after rejecting an unfinished checkpoint"

persist_install_phase complete

run_compose_upgrade() (
  # Invoked indirectly by upgrade_command.
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  detect_existing_mode() { printf 'compose\n'; }
  # shellcheck disable=SC2317,SC2329
  resolve_compose_version() { printf '%s\n' "${NEXT_UPGRADE_VERSION:-v9.9.9}"; }
  # shellcheck disable=SC2317,SC2329
  install_release_bundle() { printf 'bundle %s\n' "$*" >> "$compose_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_compose_manifests() { printf 'manifests\n' >> "$compose_calls"; }
  # shellcheck disable=SC2317,SC2329
  compose() {
    [[ "${WALNUTCMS_UPDATER_VERSION:-}" == "${WALNUTCMS_VERSION:-}" ]] || return 1
    printf '%s|%s\n' "${WALNUTCMS_VERSION:-missing}" "$*" >> "$compose_calls"
    if [[ "${FAIL_COMPOSE_UPGRADE_MIGRATION:-false}" == true && "$*" == 'run --rm -T migrate migrate --drain' ]]; then
      return 1
    fi
    if [[ "${FAIL_COMPOSE_UPGRADE_SERVICES:-false}" == true && "$*" == 'up -d --remove-orphans --wait --wait-timeout 300' ]]; then
      return 1
    fi
    if [[ "$*" == 'ps --quiet updater' ]]; then
      printf 'updater-container\n'
    fi
    if [[ "$*" == 'restart updater' ]]; then
      grep '^WALNUTCMS_VERSION=' "$INSTALL_DIR/.env" >> "$compose_calls"
    fi
  }
  upgrade_command
)

persist_compose_version v9.8.7
persist_private_value "$INSTALL_VERSION_FILE" v9.8.7
rm -f -- "$UPGRADE_VERSION_FILE" "$UPGRADE_PHASE_FILE"
compose_upgrade_env_before="$(sha256sum "$INSTALL_DIR/.env")"
: > "$compose_calls"
if FAIL_COMPOSE_UPGRADE_MIGRATION=true NEXT_UPGRADE_VERSION=v9.9.9 run_compose_upgrade; then
  die "a failed Compose upgrade migration was reported as successful"
fi
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_upgrade_env_before" ]] \
  || die "failed Compose upgrade committed the target image version"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "failed Compose upgrade changed the installed release checkpoint"
[[ "$(read_private_value "$UPGRADE_VERSION_FILE")" == "v9.9.9" ]] \
  || die "failed Compose upgrade did not preserve its selected release"
[[ "$(read_private_value "$UPGRADE_PHASE_FILE")" == "artifacts-ready" ]] \
  || die "failed Compose upgrade did not preserve its last completed phase"
if (install_command) 2>/dev/null; then
  die "install command ignored an incomplete Compose upgrade"
fi
if (repair_command) 2>/dev/null; then
  die "repair command ignored an incomplete Compose upgrade"
fi
if (
  # shellcheck disable=SC2317,SC2329
  require_root() { :; }
  uninstall_command
) 2>/dev/null; then
  die "uninstall command ignored an incomplete Compose upgrade"
fi
grep -q '^v9.9.9|pull$' "$compose_calls" || die "Compose upgrade did not pull the temporary target image"
grep -q '^v9.9.9|run --rm -T migrate migrate --drain$' "$compose_calls" \
  || die "Compose upgrade did not attempt a drained migration with the target image"
if grep -q '|up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls"; then
  die "Compose upgrade started services after its migration failed"
fi

: > "$compose_calls"
if FAIL_COMPOSE_UPGRADE_SERVICES=true NEXT_UPGRADE_VERSION=v10.0.0 run_compose_upgrade; then
  die "an unhealthy Compose upgrade was reported as successful"
fi
if grep -Eq '^(bundle |manifests$)|\|pull$' "$compose_calls"; then
  die "Compose upgrade reran its completed artifact phase"
fi
grep -q '^v9.9.9|config --quiet$' "$compose_calls" \
  || die "Compose upgrade did not verify its checkpointed target configuration"
grep -q '^v9.9.9|run --rm -T migrate migrate --drain$' "$compose_calls" \
  || die "Compose upgrade did not retry its interrupted migration"
grep -q '^v9.9.9|up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose upgrade did not wait for target services"
[[ "$(read_private_value "$UPGRADE_PHASE_FILE")" == "migrated" ]] \
  || die "unhealthy Compose services advanced the upgrade checkpoint"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "unhealthy Compose services changed the installed release"
[[ "$(sha256sum "$INSTALL_DIR/.env")" == "$compose_upgrade_env_before" ]] \
  || die "unhealthy Compose services committed the target image version"

# Model cancellation after health verification but before the version commit.
# A retry must revalidate this checkpoint instead of trusting stale readiness.
persist_upgrade_phase services-started
: > "$compose_calls"
if FAIL_COMPOSE_UPGRADE_SERVICES=true NEXT_UPGRADE_VERSION=v10.0.0 run_compose_upgrade; then
  die "a stale Compose service checkpoint was committed without revalidation"
fi
grep -q '^v9.9.9|up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose upgrade did not revalidate its service checkpoint"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "failed service-checkpoint revalidation changed the installed release"

: > "$compose_calls"
NEXT_UPGRADE_VERSION=v10.0.0 run_compose_upgrade \
  || die "resuming the healthy Compose upgrade failed"
if grep -Eq '^(bundle |manifests$)|\|pull$|\|run --rm -T migrate migrate --drain$' "$compose_calls"; then
  die "Compose upgrade reran a phase completed before service readiness"
fi
grep -q '^v9.9.9|up -d --remove-orphans --wait --wait-timeout 300$' "$compose_calls" \
  || die "Compose upgrade did not verify health before committing its version"
grep -q "^WALNUTCMS_VERSION='v9.9.9'$" "$INSTALL_DIR/.env" \
  || die "successful Compose upgrade did not commit its target version"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.9.9" ]] \
  || die "successful Compose upgrade did not commit its installed release"
grep -A1 '|restart updater$' "$compose_calls" | grep -q "^WALNUTCMS_VERSION='v9.9.9'$" \
  || die "the updater did not restart after the upgrade recorded its release"
[[ ! -e "$UPGRADE_VERSION_FILE" && ! -e "$UPGRADE_PHASE_FILE" ]] \
  || die "successful Compose upgrade left a pending checkpoint"
if grep -q '|stop ' "$compose_calls"; then
  die "Compose upgrade stopped processes before the coordinated drain"
fi

native_ready_calls="$test_root/native-ready-calls"
: > "$native_ready_calls"
(
  # shellcheck disable=SC2317,SC2329
  read_env_value() {
    case "$1" in
      PORT) printf '9090' ;;
      BIND_ADDRESS) printf '0.0.0.0' ;;
    esac
  }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_ready_calls"; }
  # shellcheck disable=SC2317,SC2329
  curl() { printf 'curl %s\n' "$*" >> "$native_ready_calls"; }
  wait_for_native_services_ready
) || die "healthy native services failed readiness verification"
grep -q '^systemctl is-active --quiet walnutcms-api.service$' "$native_ready_calls" \
  || die "native readiness did not verify the API unit"
grep -q '^systemctl is-active --quiet walnutcms-worker.service$' "$native_ready_calls" \
  || die "native readiness did not verify the worker unit"
grep -q 'http://127.0.0.1:9090/readyz' "$native_ready_calls" \
  || die "native readiness did not probe the configured API endpoint"
grep -q 'http://127.0.0.1:8081/readyz' "$native_ready_calls" \
  || die "native readiness did not probe the worker endpoint"

run_native_upgrade() (
  # Invoked indirectly by upgrade_command.
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  require_debian_family() { :; }
  # shellcheck disable=SC2317,SC2329
  require_command() { :; }
  # shellcheck disable=SC2317,SC2329
  resolve_compose_version() { printf '%s\n' "${NEXT_NATIVE_UPGRADE_VERSION:-v9.9.9}"; }
  # shellcheck disable=SC2317,SC2329
  install_release_bundle() { printf 'bundle %s\n' "$*" >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_native_binary() {
    printf 'binary\n' >> "$native_upgrade_calls"
    [[ "${FAIL_NATIVE_UPGRADE_BINARY:-false}" != true ]]
  }
  # shellcheck disable=SC2317,SC2329
  install_native_units() { printf 'units\n' >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  resume_native_proxy() { printf 'proxy\n' >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  sanitize_native_shared_env() { printf 'sanitize\n' >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  chown() { :; }
  # shellcheck disable=SC2317,SC2329
  chmod() { command chmod "$@"; }
  # shellcheck disable=SC2317,SC2329
  install() {
    if [[ "$*" == "-m 0755 $BIN_PATH ${BIN_PATH}.previous" ]]; then
      printf 'previous\n' >> "$native_upgrade_calls"
      return
    fi
    command install "$@"
  }
  # shellcheck disable=SC2317,SC2329
  installed_native_version() {
    read_private_value "$UPGRADE_VERSION_FILE" || read_private_value "$INSTALL_VERSION_FILE"
  }
  # shellcheck disable=SC2317,SC2329
  native_command() { printf 'native %s\n' "$*" >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  release_agent_maintenance() { printf 'maintenance-released\n' >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_upgrade_calls"; }
  # shellcheck disable=SC2317,SC2329
  wait_for_native_services_ready() {
    printf 'ready\n' >> "$native_upgrade_calls"
    [[ "${FAIL_NATIVE_UPGRADE_SERVICES:-false}" != true ]]
  }
  # shellcheck disable=SC2317,SC2329
  clear_upgrade_checkpoint() {
    printf 'checkpoint-cleared\n' >> "$native_upgrade_calls"
    rm -f -- "$UPGRADE_PHASE_FILE" "$UPGRADE_VERSION_FILE"
  }
  upgrade_command
)

printf 'native\n' > "$MODE_FILE"
persist_private_value "$INSTALL_VERSION_FILE" v9.8.7
persist_install_phase complete
rm -f -- "$UPGRADE_VERSION_FILE" "$UPGRADE_PHASE_FILE"
native_upgrade_calls="$test_root/native-upgrade-calls"
: > "$native_upgrade_calls"

# Model cancellation immediately after a legacy services-stopped checkpoint.
# Units can become active again before the retry, so runtime replacement must
# first reconcile that drift while preserving the originally selected release.
persist_private_value "$UPGRADE_VERSION_FILE" v9.9.9
persist_upgrade_phase services-stopped
if FAIL_NATIVE_UPGRADE_BINARY=true NEXT_NATIVE_UPGRADE_VERSION=v10.0.0 run_native_upgrade; then
  die "failed resumed native runtime replacement was reported as successful"
fi
[[ "$(read_private_value "$UPGRADE_VERSION_FILE")" == "v9.9.9" ]] \
  || die "resumed native upgrade changed its pinned release"
[[ "$(read_private_value "$UPGRADE_PHASE_FILE")" == "services-stopped" ]] \
  || die "failed resumed native runtime replacement advanced its checkpoint"
grep -q '^bundle v9.9.9$' "$native_upgrade_calls" \
  || die "resumed native upgrade did not download its pinned release"
grep -q '^systemctl stop walnutcms-api.service$' "$native_upgrade_calls" \
  || die "resumed native upgrade did not re-stop the API before runtime replacement"
grep -q '^systemctl stop walnutcms-worker.service$' "$native_upgrade_calls" \
  || die "resumed native upgrade did not re-stop the worker before runtime replacement"
rm -f -- "$UPGRADE_VERSION_FILE" "$UPGRADE_PHASE_FILE"

: > "$native_upgrade_calls"
if WALNUTCMS_UPGRADE_INITIATOR=update-agent WALNUTCMS_MAINTENANCE_HELD=1 \
  FAIL_NATIVE_UPGRADE_SERVICES=true NEXT_NATIVE_UPGRADE_VERSION=v9.9.9 run_native_upgrade; then
  die "unready native services completed the upgrade"
fi
[[ "$(read_private_value "$UPGRADE_VERSION_FILE")" == "v9.9.9" ]] \
  || die "failed native readiness did not preserve the selected upgrade release"
[[ "$(read_private_value "$UPGRADE_PHASE_FILE")" == "migrated" ]] \
  || die "failed native readiness advanced the upgrade checkpoint"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "failed native readiness committed the target release"
grep -q '^binary$' "$native_upgrade_calls" \
  || die "native upgrade did not install the target binary"
grep -q '^proxy$' "$native_upgrade_calls" \
  || die "native upgrade did not reapply the proxy routes from the release bundle"
grep -q '^native migrate$' "$native_upgrade_calls" \
  || die "agent upgrade did not reuse its pre-backup maintenance drain for migration"
if grep -q '^systemctl start walnutcms-migrate.service$' "$native_upgrade_calls"; then
  die "agent upgrade tried to acquire a second maintenance drain"
fi
release_line="$(grep -n '^maintenance-released$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
restart_line="$(grep -n '^systemctl restart walnutcms-api.service walnutcms-worker.service$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
[[ -n "$release_line" && -n "$restart_line" && "$release_line" -lt "$restart_line" ]] \
  || die "agent upgrade did not release maintenance before service readiness"
grep -q '^systemctl restart walnutcms-api.service walnutcms-worker.service$' "$native_upgrade_calls" \
  || die "native upgrade did not start the target services"
grep -q '^ready$' "$native_upgrade_calls" \
  || die "native upgrade did not check service readiness"
if grep -Eq '^systemctl stop walnutcms-(api|worker)\.service$' "$native_upgrade_calls"; then
  die "fresh native upgrade stopped services before migrate --drain"
fi
binary_line="$(grep -n '^binary$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
migrate_line="$(grep -n '^native migrate$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
[[ -n "$binary_line" && -n "$migrate_line" && "$binary_line" -lt "$migrate_line" ]] \
  || die "native upgrade did not install the drained migration binary before migrating"

: > "$native_upgrade_calls"
NEXT_NATIVE_UPGRADE_VERSION=v10.0.0 run_native_upgrade \
  || die "retrying native service readiness failed"
if grep -Eq '^systemctl stop walnutcms-(api|worker)\.service$' "$native_upgrade_calls"; then
  die "native upgrade re-stopped services after a drained migration checkpoint"
fi
if grep -Eq '^(bundle |binary$|units$|proxy$|sanitize$|systemctl start walnutcms-migrate)' "$native_upgrade_calls"; then
  die "native upgrade reran a phase completed before service readiness"
fi
grep -q '^systemctl restart walnutcms-api.service walnutcms-worker.service$' "$native_upgrade_calls" \
  || die "native upgrade did not retry its interrupted service phase"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.9.9" ]] \
  || die "successful native upgrade did not commit its pinned release"
[[ ! -e "$UPGRADE_VERSION_FILE" && ! -e "$UPGRADE_PHASE_FILE" ]] \
  || die "successful native upgrade left a pending checkpoint"
checkpoint_line="$(grep -n '^checkpoint-cleared$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
updater_line="$(grep -n '^systemctl restart walnutcms-updater.socket walnutcms-updater.service$' "$native_upgrade_calls" | head -n1 | cut -d: -f1)"
[[ -n "$checkpoint_line" && -n "$updater_line" && "$checkpoint_line" -lt "$updater_line" ]] \
  || die "native upgrade started the updater before clearing its checkpoint"

# Model cancellation after readiness and the services-started checkpoint but
# before the installed-version commit. A retry must revalidate health.
persist_private_value "$INSTALL_VERSION_FILE" v9.8.7
persist_private_value "$UPGRADE_VERSION_FILE" v9.9.9
persist_upgrade_phase services-started
: > "$native_upgrade_calls"
if FAIL_NATIVE_UPGRADE_SERVICES=true NEXT_NATIVE_UPGRADE_VERSION=v10.0.0 run_native_upgrade; then
  die "stale native readiness was committed without revalidation"
fi
grep -q '^ready$' "$native_upgrade_calls" \
  || die "native upgrade did not revalidate its services-started checkpoint"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.8.7" ]] \
  || die "failed native checkpoint revalidation changed the installed release"

: > "$native_upgrade_calls"
NEXT_NATIVE_UPGRADE_VERSION=v10.0.0 run_native_upgrade \
  || die "resuming the revalidated native upgrade failed"
if grep -Eq '^(bundle |binary$|units$|systemctl restart walnutcms-(api|worker)\.service|systemctl start walnutcms-migrate)' "$native_upgrade_calls"; then
  die "native upgrade reran completed work after its service checkpoint"
fi
grep -q '^ready$' "$native_upgrade_calls" \
  || die "native upgrade did not verify readiness before committing"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == "v9.9.9" ]] \
  || die "revalidated native upgrade did not commit its pinned release"
[[ ! -e "$UPGRADE_VERSION_FILE" && ! -e "$UPGRADE_PHASE_FILE" ]] \
  || die "revalidated native upgrade left a pending checkpoint"

proxy_test_dir="$test_root/native-proxy"
proxy_calls="$test_root/native-proxy-calls"
mkdir -p "$proxy_test_dir/deploy"
printf '__SITE_ADDRESS__ {\n\treverse_proxy 127.0.0.1:8080\n}\n' > "$proxy_test_dir/deploy/Caddyfile.native"
(
  # Read indirectly by install_native_proxy_config.
  # shellcheck disable=SC2034,SC2030
  tmp_dir="$proxy_test_dir"
  # Prevent this unit test from touching the host Caddy configuration.
  # shellcheck disable=SC2317,SC2329
  install() {
    [[ "$1" == -m && "$2" == 0644 && "$4" == /etc/caddy/Caddyfile ]] || return 1
    printf 'install %s\n' "$4" >> "$proxy_calls"
    cp -- "$3" "$proxy_test_dir/Caddyfile"
  }
  # shellcheck disable=SC2317,SC2329
  caddy() { printf 'caddy %s\n' "$*" >> "$proxy_calls"; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$proxy_calls"; }
  install_native_proxy_config cms.example.com
) || die "rendering the native Caddy configuration failed"
grep -q '^cms.example.com {$' "$proxy_test_dir/Caddyfile" \
  || die "native Caddy configuration did not contain the selected site address"
validate_line="$(grep -n "^caddy validate --adapter caddyfile --config $proxy_test_dir/Caddyfile.native.rendered$" "$proxy_calls" | head -n1 | cut -d: -f1)"
install_line="$(grep -n '^install /etc/caddy/Caddyfile$' "$proxy_calls" | head -n1 | cut -d: -f1)"
[[ -n "$validate_line" && -n "$install_line" && "$validate_line" -lt "$install_line" ]] \
  || die "native Caddy configuration was not validated before replacing the live file"
grep -q '^systemctl enable caddy$' "$proxy_calls" \
  || die "native Caddy service was not enabled"
grep -q '^systemctl reload-or-restart caddy$' "$proxy_calls" \
  || die "native Caddy service was not reloaded with the new routes"

printf '%s\n' 'APP_URL="https://cms.example.com"' 'TRUSTED_PROXY_HOPS="1"' >> "$ENV_FILE"
: > "$proxy_calls"
(
  # shellcheck disable=SC2317,SC2329
  apt_get() { printf 'apt %s\n' "$*" >> "$proxy_calls"; }
  # shellcheck disable=SC2317,SC2329
  apt_candidate() { :; }
  # shellcheck disable=SC2317,SC2329
  add_apt_source() { printf 'source %s\n' "$1" >> "$proxy_calls"; }
  # shellcheck disable=SC2317,SC2329
  caddy_installed() { return 1; }
  # shellcheck disable=SC2317,SC2329
  install_native_proxy_config() { printf 'site %s\n' "$1" >> "$proxy_calls"; }
  resume_native_proxy
) || die "resuming the preserved native proxy failed"
[[ "$(head -n2 "$proxy_calls")" == $'source caddy-stable\napt install -y caddy' ]] \
  || die "native proxy resume did not restore Caddy where the system has no package for it"
grep -q '^site cms.example.com$' "$proxy_calls" \
  || die "native proxy resume did not derive the preserved site address"
: > "$proxy_calls"
(
  # shellcheck disable=SC2317,SC2329
  apt_get() { printf 'apt %s\n' "$*" >> "$proxy_calls"; }
  # shellcheck disable=SC2317,SC2329
  caddy_installed() { return 0; }
  # shellcheck disable=SC2317,SC2329
  install_native_proxy_config() { printf 'site %s\n' "$1" >> "$proxy_calls"; }
  resume_native_proxy
) || die "reapplying the native proxy with Caddy present failed"
if grep -q '^apt' "$proxy_calls"; then
  die "native proxy reapply reinstalled an existing Caddy package"
fi
grep -q '^site cms.example.com$' "$proxy_calls" \
  || die "native proxy reapply did not render the site configuration"

# psql fills in :'password' only for SQL from standard input, not --command.
postgres_calls="$test_root/postgres-calls"
: > "$postgres_calls"
(
  # shellcheck disable=SC2317,SC2329
  apt_get() { :; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { :; }
  # shellcheck disable=SC2317,SC2329
  runuser() {
    if [[ "$*" == *--set=password=* ]]; then
      printf '%s | %s\n' "$*" "$(cat)" >> "$postgres_calls"
    fi
  }
  configure_local_postgres local-password
) || die "configuring the local PostgreSQL failed"
grep -q -- "--set=password=local-password | ALTER ROLE walnutcms WITH LOGIN PASSWORD :'password';$" "$postgres_calls" \
  || die "the local PostgreSQL password was not set through standard input"

sync_bundle_dir="$test_root/sync-bundle"
sync_calls="$test_root/sync-calls"
mkdir -p "$sync_bundle_dir"
printf '[Unit]\n' > "$sync_bundle_dir/walnutcms-api.service"
tar -C "$sync_bundle_dir" -czf "$test_root/walnutcms_deploy.tar.gz" .
(
  # shellcheck disable=SC2317,SC2329
  detect_existing_mode() { printf 'native\n'; }
  # tmp_dir is set by ensure_base_tools inside sync_deploy_command.
  # shellcheck disable=SC2317,SC2329,SC2031
  install_native_units() {
    [[ -f "$tmp_dir/deploy/walnutcms-api.service" ]] || return 1
    printf 'units\n' >> "$sync_calls"
  }
  # shellcheck disable=SC2317,SC2329
  resume_native_proxy() { printf 'proxy\n' >> "$sync_calls"; }
  # shellcheck disable=SC2317,SC2329
  installed_native_version() { printf 'v9.9.0\n'; }
  # shellcheck disable=SC2317,SC2329
  chmod() {
    if [[ "$*" == *" $BIN_PATH" ]]; then printf 'chmod %s\n' "$*" >> "$sync_calls"; else command chmod "$@"; fi
  }
  WALNUTCMS_DEPLOY_BUNDLE="$test_root/walnutcms_deploy.tar.gz" sync_deploy_command
) || die "applying a controller-staged native deployment bundle failed"
[[ "$(cat "$sync_calls")" == "chmod 0755 $BIN_PATH"$'\nunits\nproxy' ]] \
  || die "native bundle sync did not repair the binary, install units and then reapply the proxy"
[[ "$(read_private_value "$INSTALL_VERSION_FILE")" == v9.9.0 ]] \
  || die "native bundle sync did not record the release for later installer runs"
: > "$sync_calls"
(
  # shellcheck disable=SC2317,SC2329
  detect_existing_mode() { printf 'native\n'; }
  # shellcheck disable=SC2317,SC2329
  install_native_app_units() { printf 'app-units\n' >> "$sync_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_native_units() { printf 'units\n' >> "$sync_calls"; }
  # shellcheck disable=SC2317,SC2329
  resume_native_proxy() { printf 'proxy\n' >> "$sync_calls"; }
  # shellcheck disable=SC2317,SC2329
  installed_native_version() { printf 'v9.9.0\n'; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$sync_calls"; }
  WALNUTCMS_DEPLOY_BUNDLE="$test_root/walnutcms_deploy.tar.gz" WALNUTCMS_DEPLOY_SCOPE=application \
    sync_deploy_command
) || die "applying an older release's application units failed"
[[ "$(cat "$sync_calls")" == $'app-units\nsystemctl daemon-reload' ]] \
  || die "rollback bundle sync touched the controller, updater or proxy"
if (
  # shellcheck disable=SC2317,SC2329
  detect_existing_mode() { printf 'native\n'; }
  WALNUTCMS_DEPLOY_BUNDLE="$test_root/missing.tar.gz" sync_deploy_command
) 2>/dev/null; then
  die "native bundle sync accepted a missing bundle"
fi

compose_bundle_dir="$test_root/compose-bundle"
mkdir -p "$compose_bundle_dir"
for file in compose.yml compose.postgres.yml compose.updater.yml Caddyfile update-public-key.pem; do
  printf 'new %s\n' "$file" > "$compose_bundle_dir/$file"
  printf 'old %s\n' "$file" > "$INSTALL_DIR/$file"
done
tar -C "$compose_bundle_dir" -czf "$test_root/compose_deploy.tar.gz" .
sync_compose_deploy() (
  # The updater container has no mode file.
  # shellcheck disable=SC2317,SC2329
  detect_existing_mode() { return 1; }
  WALNUTCMS_DEPLOY_BUNDLE="$test_root/compose_deploy.tar.gz" WALNUTCMS_DEPLOY_SCOPE="$1" sync_deploy_command
)
sync_compose_deploy application || die "applying an older release's Compose manifests failed"
[[ "$(cat "$INSTALL_DIR/compose.yml" "$INSTALL_DIR/compose.postgres.yml")" == $'new compose.yml\nnew compose.postgres.yml' ]] \
  || die "a rollback did not apply the older release's application manifests"
[[ "$(cat "$INSTALL_DIR/compose.updater.yml" "$INSTALL_DIR/Caddyfile")" == $'old compose.updater.yml\nold Caddyfile' ]] \
  || die "a rollback moved the updater or proxy backwards"
caddyfile_inode="$(stat -c '%i' "$INSTALL_DIR/Caddyfile")"
sync_compose_deploy full || die "applying a release's Compose manifests failed"
[[ "$(cat "$INSTALL_DIR/compose.updater.yml" "$INSTALL_DIR/Caddyfile")" == $'new compose.updater.yml\nnew Caddyfile' ]] \
  || die "an upgrade did not apply the updater and proxy files"
[[ "$(stat -c '%i' "$INSTALL_DIR/Caddyfile")" == "$caddyfile_inode" ]] \
  || die "the Caddyfile was replaced, which the running proxy cannot see"
[[ "$(cat "$INSTALL_DIR/update-public-key.pem")" == 'old update-public-key.pem' ]] \
  || die "a release replaced the key that verifies releases"

run_native_resume() (
  # Invoked indirectly by install_command and install_native.
  # shellcheck disable=SC2317,SC2329
  ensure_base_tools() { :; }
  # shellcheck disable=SC2317,SC2329
  require_debian_family() { :; }
  # shellcheck disable=SC2317,SC2329
  require_command() { :; }
  # shellcheck disable=SC2317,SC2329
  apt_get() { printf 'apt %s\n' "$*" >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_release_bundle() { printf 'bundle %s\n' "$*" >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  validate_postgres_client_compatibility() { printf 'database %s\n' "$*" >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  ensure_native_account() { printf 'account\n' >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  install_native_binary() {
    printf 'binary\n' >> "$native_calls"
    [[ "${FAIL_NATIVE_BINARY:-false}" != true ]]
  }
  # shellcheck disable=SC2317,SC2329
  install_native_units() { printf 'units\n' >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  chown() { :; }
  # shellcheck disable=SC2317,SC2329
  systemctl() {
    printf 'systemctl %s\n' "$*" >> "$native_calls"
    if [[ "${FAIL_NATIVE_STOP:-false}" == true && "$*" == 'stop walnutcms-api.service' ]]; then
      return 1
    fi
  }
  # shellcheck disable=SC2317,SC2329
  installed_native_version() { printf 'v9.8.7\n'; }
  # shellcheck disable=SC2317,SC2329
  native_command() { printf 'native %s\n' "$*" >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  issue_native_setup_token() { :; }
  # shellcheck disable=SC2317,SC2329
  resume_native_proxy() { printf 'proxy\n' >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  verify_native_proxy() { printf 'proxy-verify\n' >> "$native_calls"; }
  # shellcheck disable=SC2317,SC2329
  native_setup_status() { printf '{"state":"%s"}\n' "${NATIVE_SETUP_STATE:-token_required}"; }
  # shellcheck disable=SC2317,SC2329
  wait_for_native_services_ready() {
    printf 'ready\n' >> "$native_calls"
    [[ "${FAIL_NATIVE_READY:-false}" != true ]]
  }
  install_command
)

printf 'native\n' > "$MODE_FILE"
printf 'incomplete\n' > "$INSTALL_STATE_FILE"
printf 'configured\n' > "$INSTALL_PHASE_FILE"
printf 'v9.8.7\n' > "$INSTALL_VERSION_FILE"
printf 'existing\n' > "$INSTALL_DATABASE_MODE_FILE"
native_env_before="$(sha256sum "$ENV_FILE")"
native_calls="$test_root/native-calls"
: > "$native_calls"
if FAIL_NATIVE_STOP=true run_native_resume; then
  die "a failed native service stop was reported as successful"
fi
[[ "$(tr -d '[:space:]' < "$INSTALL_PHASE_FILE")" == "database-ready" ]] \
  || die "failed native service stop did not preserve the last completed checkpoint"
if grep -q '^binary$' "$native_calls"; then
  die "native resume replaced the binary after a service stop failed"
fi

: > "$native_calls"
if FAIL_NATIVE_BINARY=true run_native_resume; then
  die "a failed resumed native binary install was reported as successful"
fi
[[ "$(tr -d '[:space:]' < "$INSTALL_PHASE_FILE")" == "services-stopped" ]] \
  || die "failed native runtime install advanced its checkpoint"
[[ "$(sha256sum "$ENV_FILE")" == "$native_env_before" ]] \
  || die "failed native resume changed its preserved configuration"
grep -q '^systemctl stop walnutcms-api.service$' "$native_calls" \
  || die "native resume did not stop the API before the interrupted runtime phase"
if grep -q '^native migrate$' "$native_calls"; then
  die "native resume migrated after its runtime phase failed"
fi

: > "$native_calls"
run_native_resume || die "resuming an incomplete native deployment failed"
[[ "$(sha256sum "$ENV_FILE")" == "$native_env_before" ]] \
  || die "resuming an incomplete native deployment changed its secrets"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "awaiting-claim" ]] \
  || die "native resume did not persist the awaiting-claim state"
grep -q '^database postgres://example$' "$native_calls" \
  || die "native resume did not validate the preserved database"
grep -q '^proxy$' "$native_calls" || die "native resume did not reconcile its proxy configuration"
grep -q '^binary$' "$native_calls" || die "native resume did not restore the binary"
grep -q '^units$' "$native_calls" || die "native resume did not restore the systemd units"
grep -q '^systemctl stop walnutcms-api.service$' "$native_calls" \
  || die "native resume did not stop a surviving API service"
grep -q '^systemctl stop walnutcms-worker.service$' "$native_calls" \
  || die "native resume did not stop a surviving worker service"
grep -q '^native migrate$' "$native_calls" \
  || die "native resume did not run migrations"
grep -q '^systemctl enable walnutcms-api.service walnutcms-worker.service$' "$native_calls" \
  || die "native resume did not enable services"
grep -q '^systemctl restart walnutcms-api.service walnutcms-worker.service$' "$native_calls" \
  || die "native resume did not restart services with the installed binary"
grep -q '^ready$' "$native_calls" \
  || die "native resume did not verify service readiness"
stop_line="$(grep -n '^systemctl stop walnutcms-api.service$' "$native_calls" | head -n1 | cut -d: -f1)"
binary_line="$(grep -n '^binary$' "$native_calls" | head -n1 | cut -d: -f1)"
migrate_line="$(grep -n '^native migrate$' "$native_calls" | head -n1 | cut -d: -f1)"
((stop_line < binary_line && binary_line < migrate_line)) \
  || die "native resume did not stop services before binary replacement and migration"

: > "$native_calls"
NATIVE_SETUP_STATE=initialized run_native_resume \
  || die "verifying a completed initialized native deployment failed"
[[ "$(sha256sum "$ENV_FILE")" == "$native_env_before" ]] \
  || die "resuming an awaiting-claim native deployment changed its secrets"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "awaiting-claim" ]] \
  || die "awaiting-claim native resume changed the installation state"
if grep -Eq '^(bundle|account|binary|units|proxy$|native migrate$|systemctl restart walnutcms-(api|worker)\.service)' "$native_calls"; then
  die "completed native phases were executed again"
fi
grep -q '^systemctl restart walnutcms-updater.socket walnutcms-updater.service$' "$native_calls" \
  || die "completed native maintenance did not refresh the updater"
grep -q '^native schema check$' "$native_calls" \
  || die "completed native resume did not verify the migrated schema"
grep -q '^proxy-verify$' "$native_calls" \
  || die "completed native resume did not verify its proxy checkpoint"

(
  # Invoked indirectly by uninstall_command.
  # shellcheck disable=SC2317,SC2329
  require_root() { :; }
  # shellcheck disable=SC2317,SC2329
  confirm() { return 0; }
  # shellcheck disable=SC2317,SC2329
  systemctl() { printf 'systemctl %s\n' "$*" >> "$native_calls"; }
  # Prevent this unit test from touching host systemd paths or binaries.
  # shellcheck disable=SC2317,SC2329
  rm() { printf 'rm %s\n' "$*" >> "$native_calls"; }
  uninstall_command
) || die "uninstalling the native deployment failed"
[[ "$(tr -d '[:space:]' < "$MODE_FILE")" == "native" ]] \
  || die "native uninstall removed the mode needed for a safe reinstall"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "uninstalled" ]] \
  || die "native uninstall did not record its preserved state"
[[ "$(sha256sum "$ENV_FILE")" == "$native_env_before" ]] \
  || die "native uninstall changed its preserved environment"

: > "$native_calls"
run_native_resume || die "reinstalling a preserved native deployment failed"
[[ "$(sha256sum "$ENV_FILE")" == "$native_env_before" ]] \
  || die "reinstalling a preserved native deployment changed its secrets"
[[ "$(tr -d '[:space:]' < "$INSTALL_STATE_FILE")" == "awaiting-claim" ]] \
  || die "native reinstall did not restore the active installation state"
grep -q '^database postgres://example$' "$native_calls" \
  || die "native reinstall did not validate the preserved database"
grep -q '^proxy$' "$native_calls" || die "native reinstall did not reconcile its proxy configuration"
grep -q '^binary$' "$native_calls" || die "native reinstall did not restore the binary"
grep -q '^units$' "$native_calls" || die "native reinstall did not restore the systemd units"
grep -q '^native migrate$' "$native_calls" \
  || die "native reinstall did not run migrations"
grep -q '^systemctl enable walnutcms-api.service walnutcms-worker.service$' "$native_calls" \
  || die "native reinstall did not enable services"
grep -q '^systemctl restart walnutcms-api.service walnutcms-worker.service$' "$native_calls" \
  || die "native reinstall did not restart services"

(
  # shellcheck disable=SC2317,SC2329
  restic() { printf '%s\n' "$FAKE_RESTIC_VERSION"; }
  for current in 'restic 0.20.0 compiled with go1.24.5 on linux/amd64' 'restic 0.17.3 compiled with go1.23 on linux/arm64' 'restic 1.0.0 compiled with go1.26 on linux/amd64'; do
    FAKE_RESTIC_VERSION="$current" restic_is_current || die "restic was not accepted: $current"
  done
  for old in 'restic 0.16.4 compiled with go1.22.2 on linux/amd64' 'restic 0.14.0 compiled with go1.19.8 on linux/amd64' 'not restic'; do
    if FAKE_RESTIC_VERSION="$old" restic_is_current; then
      die "an unusable restic was accepted: $old"
    fi
  done
  for arch in amd64 arm64; do
    restic_checksum "$arch" >/dev/null || die "restic has no checksum for $arch"
  done
)

printf 'installer tests passed\n'
