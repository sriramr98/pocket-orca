#!/bin/sh
# Orca Host startup script.
# Restores Host State on the persistent volume and starts Orca server.
set -eu

ORCA_DATA_DIR="${ORCA_DATA_DIR:-/data}"
ORCA_MACHINE_ID_PATH="${ORCA_MACHINE_ID_PATH:-/etc/machine-id}"
ORCA_BOOT_ID_PATH="${ORCA_BOOT_ID_PATH:-/proc/sys/kernel/random/boot_id}"
ORCA_UUID_PATH="${ORCA_UUID_PATH:-/proc/sys/kernel/random/uuid}"
ORCA_BIN="${ORCA_BIN:-orca-ide}"

configure_host_state() {
  HOME="${ORCA_DATA_DIR}/home"
  export HOME

  XDG_CONFIG_HOME="${HOME}/.config"
  export XDG_CONFIG_HOME

  # Keep Orca user data inside the persistent volume.
  case "${ORCA_USER_DATA_PATH:-}" in
    "${ORCA_DATA_DIR}"/*) ;;
    *) unset ORCA_USER_DATA_PATH ;;
  esac

  # Keep temporary daemon sockets on ephemeral /tmp instead of Host State.
  TMPDIR="/tmp"
  export TMPDIR

  ORCA_USER_DATA_ROOT="${ORCA_USER_DATA_PATH:-${XDG_CONFIG_HOME}/orca}"
  mkdir -p \
    "$ORCA_DATA_DIR" \
    "$HOME" \
    "$XDG_CONFIG_HOME" \
    "$ORCA_USER_DATA_ROOT" \
    "${HOME}/.orca" \
    "${HOME}/orca/workspaces"

  host_env_file="${HOME}/.config/orca-host/env"
  if [ -f "$host_env_file" ]; then
    # shellcheck disable=SC1090
    . "$host_env_file"
  fi
}

is_valid_machine_id() {
  printf '%s' "$1" | grep -Eq '^[0-9a-f]{32}$' && [ "$1" != "00000000000000000000000000000000" ]
}

generate_machine_id() {
  if [ -r "$ORCA_UUID_PATH" ]; then
    tr -d '\n-' < "$ORCA_UUID_PATH"
    return 0
  fi
  od -An -tx1 -N16 /dev/urandom | tr -d ' \n'
}

ensure_machine_id() {
  persisted_file="${ORCA_DATA_DIR}/machine-id"
  target_dir="$(dirname "$ORCA_MACHINE_ID_PATH")"
  mkdir -p "$ORCA_DATA_DIR" "$target_dir"

  if [ -s "$persisted_file" ]; then
    machine_id="$(tr -d '[:space:]' < "$persisted_file")"
    if ! is_valid_machine_id "$machine_id"; then
      printf 'Invalid persisted machine-id in %s\n' "$persisted_file" >&2
      exit 1
    fi
  else
    machine_id="$(generate_machine_id)"
    if ! is_valid_machine_id "$machine_id"; then
      printf 'Failed to generate a valid machine-id\n' >&2
      exit 1
    fi
    tmp_persisted="${persisted_file}.tmp.$$"
    printf '%s\n' "$machine_id" > "$tmp_persisted"
    chmod 0444 "$tmp_persisted"
    mv -f "$tmp_persisted" "$persisted_file"
  fi

  tmp_target="${ORCA_MACHINE_ID_PATH}.tmp.$$"
  printf '%s\n' "$machine_id" > "$tmp_target"
  chmod 0444 "$tmp_target"
  mv -f "$tmp_target" "$ORCA_MACHINE_ID_PATH"
}

is_pid_alive() {
  pid="$1"
  if [ -d /proc ]; then
    [ -d "/proc/${pid}" ]
    return $?
  fi
  kill -0 "$pid" 2>/dev/null
}

verify_local_lock_safe() {
  lock_file=""
  for candidate in "${ORCA_USER_DATA_ROOT}/orcad.lock" "${ORCA_USER_DATA_ROOT}/orcad-instance.lock"; do
    if [ -e "$candidate" ]; then
      lock_file="$candidate"
      break
    fi
  done
  if [ -z "$lock_file" ]; then
    return 1
  fi

  if [ ! -s "$lock_file" ]; then
    # An empty zero-byte lock file (for example from a live-volume snapshot) holds no active owner.
    rm -f "$lock_file"
    return 0
  fi

  lock_json="$(tr -d '\r\n' < "$lock_file")"
  lock_pid="$(printf '%s' "$lock_json" | sed -n 's/.*"pid"[[:space:]]*:[[:space:]]*\([0-9][0-9]*\).*/\1/p')"
  lock_boot_id="$(printf '%s' "$lock_json" | sed -n 's/.*"bootId"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p')"

  if [ -z "$lock_pid" ]; then
    printf 'Refusing to start: unreadable Orca profile lock at %s\n' "$lock_file" >&2
    return 3
  fi

  current_boot_id=""
  if [ -r "$ORCA_BOOT_ID_PATH" ]; then
    current_boot_id="$(tr -d '[:space:]' < "$ORCA_BOOT_ID_PATH")"
  fi

  if [ -n "$lock_boot_id" ] && [ -n "$current_boot_id" ] && [ "$lock_boot_id" != "$current_boot_id" ]; then
    # The lock belongs to an earlier boot, so remove it safely.
    rm -f "$lock_file"
    return 0
  fi

  if is_pid_alive "$lock_pid"; then
    printf 'Refusing to start: live process %s holds Orca profile lock at %s\n' "$lock_pid" "$lock_file" >&2
    return 3
  fi

  # The lock holder process is dead in this boot, so remove it safely.
  rm -f "$lock_file"
  return 0
}

reclaim_stale_lock() {
  set +e
  "$ORCA_BIN" serve --reclaim-stale-lock --data-root "$ORCA_USER_DATA_ROOT" --yes
  reclaim_rc=$?
  set -e

  case "$reclaim_rc" in
    0|4)
      return 0
      ;;
    1)
      verify_local_lock_safe
      return $?
      ;;
    *)
      return "$reclaim_rc"
      ;;
  esac
}

configure_host_state
ensure_machine_id
reclaim_stale_lock
if [ -n "${ORCA_HOST_HELPER_TOKEN:-}" ] && command -v orca-host-helper >/dev/null 2>&1; then
  orca-host-helper &
fi
exec "$ORCA_BIN" serve --supervise --no-pairing "$@"
