#!/usr/bin/env bash
set -euo pipefail

REPO_ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ENTRYPOINT="${REPO_ROOT}/host/entrypoint.sh"

PASS_COUNT=0
FAIL_COUNT=0

fail() {
  echo "FAIL: $1" >&2
  exit 1
}

pass() {
  echo "PASS: $1"
  PASS_COUNT=$((PASS_COUNT + 1))
}

assert_eq() {
  local expected="$1"
  local actual="$2"
  local msg="$3"
  if [[ "$expected" != "$actual" ]]; then
    fail "${msg}: expected '${expected}', got '${actual}'"
    return 1
  fi
}

assert_matches() {
  local pattern="$1"
  local actual="$2"
  local msg="$3"
  if [[ ! "$actual" =~ $pattern ]]; then
    fail "${msg}: '${actual}' does not match '${pattern}'"
    return 1
  fi
}

TMP_DIRS=()
cleanup() {
  for d in "${TMP_DIRS[@]:-}"; do
    if [[ -n "$d" ]]; then
      rm -rf "$d"
    fi
  done
}
trap cleanup EXIT

make_temp_dir() {
  local d
  d="$(mktemp -d)"
  TMP_DIRS+=("$d")
  printf '%s' "$d"
}

make_stub_orca() {
  local bin_dir="$1"
  local log_file="$2"
  local reclaim_rc="${3:-4}"
  mkdir -p "$bin_dir"
  cat > "${bin_dir}/orca-ide" <<EOF
#!/usr/bin/env bash
set -euo pipefail
echo "ARGS:\$* HOME:\${HOME:-} TMPDIR:\${TMPDIR:-} GH_TOKEN:\${GH_TOKEN:-} MACHINE_ID:\$(cat "\${ORCA_MACHINE_ID_PATH:-/etc/machine-id}" 2>/dev/null || true)" >> "${log_file}"
if [[ "\${1:-}" == "serve" && "\${2:-}" == "--reclaim-stale-lock" ]]; then
  exit ${reclaim_rc}
fi
if [[ " \$* " != *" --no-pairing "* ]]; then
  echo "Pairing URL: orca://pair?code=leak-test"
  echo "Mobile pairing QR:"
fi
echo "orca_server_ready"
exit 0
EOF
  chmod +x "${bin_dir}/orca-ide"
}

test_machine_id_persists_and_restores_across_restarts() {
  local tmp_root="${TEST_TMP_ROOT}"

  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"

  make_stub_orca "$stub_bin" "$stub_log" 4

  # First boot: no persisted machine-id exists yet.
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  if [[ ! -f "${data_dir}/machine-id" ]]; then
    fail "first boot must create ${data_dir}/machine-id"
    return 1
  fi

  local first_id
  first_id="$(cat "${data_dir}/machine-id")"
  assert_matches '^[0-9a-f]{32}$' "$first_id" "persisted machine-id must be 32 lowercase hex chars"
  if [[ "$first_id" == "00000000000000000000000000000000" ]]; then
    fail "persisted machine-id must not be all zeros"
    return 1
  fi
  assert_eq "$first_id" "$(cat "$os_machine_id")" "OS machine-id must match persisted machine-id on first boot"

  # Second boot (simulates new container rootfs with different ephemeral OS machine-id).
  rm -f "$os_machine_id"
  echo "ffffffffffffffffffffffffffffffff" > "$os_machine_id"
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  assert_eq "$first_id" "$(cat "${data_dir}/machine-id")" "persisted machine-id must not change on restart"
  assert_eq "$first_id" "$(cat "$os_machine_id")" "OS machine-id must restore persisted machine-id on restart"

  echo "PASS: machine-id persists and restores across restarts"
}

test_host_state_layout_and_ephemeral_tmp() {
  local tmp_root="${TEST_TMP_ROOT}"

  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"

  make_stub_orca "$stub_bin" "$stub_log" 4

  # Force a poisoned HOME and TMPDIR inside data_dir to verify entrypoint normalizes both.
  HOME="/nonexistent/home" \
  TMPDIR="${data_dir}/bad-tmp" \
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  local expected_home="${data_dir}/home"
  for dir in \
    "$expected_home" \
    "${expected_home}/.config/orca" \
    "${expected_home}/.orca" \
    "${expected_home}/orca/workspaces"; do
    if [[ ! -d "$dir" ]]; then
      fail "missing persistent Host State directory: ${dir}"
      return 1
    fi
  done

  local log_line
  log_line="$(tail -n 1 "$stub_log")"
  assert_matches "HOME:${expected_home} " "$log_line" "HOME must map to persistent volume"
  assert_matches "TMPDIR:/tmp " "$log_line" "TMPDIR must remain on ephemeral /tmp"

  echo "PASS: Host State directories live on volume while TMPDIR stays ephemeral"
}

test_launches_supervised_serve_without_pairing_logs() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"

  make_stub_orca "$stub_bin" "$stub_log" 4

  local output
  output="$(
    ORCA_DATA_DIR="$data_dir" \
    ORCA_MACHINE_ID_PATH="$os_machine_id" \
    ORCA_BIN="${stub_bin}/orca-ide" \
      "$ENTRYPOINT" 2>&1
  )"

  if [[ "$output" == *"orca://pair"* || "$output" == *"Mobile pairing QR"* ]]; then
    fail "startup logs must not contain pairing URL or QR output: ${output}"
    return 1
  fi

  local expected_data_root="${data_dir}/home/.config/orca"
  local line1 line2
  line1="$(sed -n '1p' "$stub_log")"
  line2="$(sed -n '2p' "$stub_log")"
  assert_matches "^ARGS:serve --reclaim-stale-lock --data-root ${expected_data_root} --yes " "$line1" "must check stale lock before launch"
  assert_matches "^ARGS:serve --supervise --no-pairing " "$line2" "must launch supervised serve with --no-pairing"

  echo "PASS: launches supervised Orca server without pairing output"
}

test_reclaimed_stale_lock_allows_launch() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"

  make_stub_orca "$stub_bin" "$stub_log" 0

  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  local line2
  line2="$(sed -n '2p' "$stub_log")"
  assert_matches "^ARGS:serve --supervise --no-pairing " "$line2" "must launch serve after stale lock reclaim succeeds"

  echo "PASS: reclaimed stale lock allows launch"
}

test_live_lock_refuses_launch_without_deleting_lock() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local boot_id_file="${tmp_root}/boot_id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"
  local user_data="${data_dir}/home/.config/orca"
  local lock_file="${user_data}/orcad.lock"

  echo "boot-111" > "$boot_id_file"
  mkdir -p "$user_data"
  # Use a background sleep process as a live lock holder in this boot.
  sleep 30 &
  local holder_pid=$!

  printf '{"pid":%d,"bootId":"boot-111"}\n' "$holder_pid" > "$lock_file"
  make_stub_orca "$stub_bin" "$stub_log" 1

  local rc=0
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BOOT_ID_PATH="$boot_id_file" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1 || rc=$?

  kill "$holder_pid" 2>/dev/null || true
  wait "$holder_pid" 2>/dev/null || true

  if [[ "$rc" -eq 0 ]]; then
    fail "live profile lock must refuse startup with non-zero exit"
    return 1
  fi
  if [[ ! -f "$lock_file" ]]; then
    fail "live profile lock file must not be deleted"
    return 1
  fi
  if grep -q "serve --supervise" "$stub_log"; then
    fail "must not launch serve when a live process holds the lock"
    return 1
  fi

  echo "PASS: live profile lock refuses launch without deleting lock"
}

test_local_dead_lock_or_prior_boot_allows_launch() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local boot_id_file="${tmp_root}/boot_id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"
  local user_data="${data_dir}/home/.config/orca"
  local lock_file="${user_data}/orcad.lock"

  echo "boot-222" > "$boot_id_file"
  mkdir -p "$user_data"
  # Even if PID 1 exists in this container, a different bootId proves the lock is from a prior boot.
  printf '{"pid":1,"bootId":"boot-111"}\n' > "$lock_file"
  make_stub_orca "$stub_bin" "$stub_log" 1

  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BOOT_ID_PATH="$boot_id_file" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  local line2
  line2="$(sed -n '2p' "$stub_log")"
  assert_matches "^ARGS:serve --supervise --no-pairing " "$line2" "prior-boot lock must allow serve to reclaim locally"

  # Same bootId with a guaranteed-dead PID must also allow launch.
  : > "$stub_log"
  printf '{"pid":999999,"bootId":"boot-222"}\n' > "$lock_file"
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BOOT_ID_PATH="$boot_id_file" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  line2="$(sed -n '2p' "$stub_log")"
  assert_matches "^ARGS:serve --supervise --no-pairing " "$line2" "dead-PID local lock must allow serve to reclaim locally"
  if [[ -e "$lock_file" ]]; then
    fail "verified stale lock must be removed before launching serve"
    return 1
  fi

  # A zero-byte lock file left by a live-volume snapshot must also be cleared cleanly.
  : > "$stub_log"
  : > "$lock_file"
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BOOT_ID_PATH="$boot_id_file" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  line2="$(sed -n '2p' "$stub_log")"
  assert_matches "^ARGS:serve --supervise --no-pairing " "$line2" "empty zero-byte lock must allow serve to launch"
  if [[ -e "$lock_file" ]]; then
    fail "empty zero-byte lock must be removed before launching serve"
    return 1
  fi

  echo "PASS: dead or prior-boot lock allows launch"
}

test_corrupt_lock_refuses_launch() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"
  local user_data="${data_dir}/home/.config/orca"
  local lock_file="${user_data}/orcad.lock"

  mkdir -p "$user_data"
  echo "not-json" > "$lock_file"
  make_stub_orca "$stub_bin" "$stub_log" 1

  local rc=0
  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1 || rc=$?

  if [[ "$rc" -eq 0 ]]; then
    fail "corrupt lock file must refuse startup with non-zero exit"
  fi
  if [[ ! -f "$lock_file" ]]; then
    fail "corrupt lock file must not be deleted"
  fi
  if grep -q "serve --supervise" "$stub_log"; then
    fail "must not launch serve when lock file is corrupt"
  fi

  echo "PASS: corrupt lock refuses launch without deleting lock"
}

test_dockerfile_contract() {
  local dockerfile="${REPO_ROOT}/host/Dockerfile"
  if [[ ! -f "$dockerfile" ]]; then
    fail "missing ${dockerfile}"
  fi

  local content
  content="$(cat "$dockerfile")"

  for required in \
    "debian:bookworm-slim" \
    "tini" \
    "build-essential" \
    "nodejs" \
    "npm" \
    "@anthropic-ai/claude-code" \
    "git" \
    "gh" \
    "ca-certificates" \
    "libstdc++6" \
    "libgcc-s1" \
    "1.4.287" \
    "orca-server-linux-x64.tar.gz" \
    "a3a0240109ff4d968b5916eb83ae33b7bac2922179357e68fcfe3556b6ab1e15" \
    "sha256sum -c" \
    "HOME=/data/home" \
    "TMPDIR=/tmp" \
    'ENTRYPOINT ["/usr/bin/tini", "-s", "--"]' \
    'CMD ["/usr/local/bin/orca-host-entrypoint"]'; do
    if [[ "$content" != *"$required"* ]]; then
      fail "Dockerfile missing required directive or dependency: ${required}"
    fi
  done

  for forbidden in \
    "ORCA_HEADLESS_SECRET_STORE=plaintext" \
    "electron" \
    "libfuse2" \
    "xvfb"; do
    if echo "$content" | grep -iq "$forbidden"; then
      fail "Dockerfile must not include: ${forbidden}"
    fi
  done

  echo "PASS: Dockerfile meets pinned headless Orca Host contract"
}

test_persisted_host_env_loads_gh_token() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"
  local env_dir="${data_dir}/home/.config/orca-host"

  mkdir -p "$env_dir"
  printf "export GH_TOKEN='github_pat_test_123'\n" > "${env_dir}/env"
  make_stub_orca "$stub_bin" "$stub_log" 4

  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  local log_line
  log_line="$(tail -n 1 "$stub_log")"
  assert_matches "GH_TOKEN:github_pat_test_123 " "$log_line" "persisted Host State env must export GH_TOKEN"

  echo "PASS: persisted Host State env exports GH_TOKEN"
}

test_machine_id_from_kernel_uuid_strips_hyphens() {
  local tmp_root="${TEST_TMP_ROOT}"
  local data_dir="${tmp_root}/data"
  local os_machine_id="${tmp_root}/etc-machine-id"
  local uuid_file="${tmp_root}/uuid"
  local stub_bin="${tmp_root}/bin"
  local stub_log="${tmp_root}/orca.log"

  printf '12345678-90ab-cdef-1234-567890abcdef\n' > "$uuid_file"
  make_stub_orca "$stub_bin" "$stub_log" 4

  ORCA_DATA_DIR="$data_dir" \
  ORCA_MACHINE_ID_PATH="$os_machine_id" \
  ORCA_UUID_PATH="$uuid_file" \
  ORCA_BIN="${stub_bin}/orca-ide" \
    "$ENTRYPOINT" >/dev/null 2>&1

  assert_eq "1234567890abcdef1234567890abcdef" "$(cat "${data_dir}/machine-id")" "UUID-derived machine-id must strip hyphens and newline"
  assert_eq "1234567890abcdef1234567890abcdef" "$(cat "$os_machine_id")" "OS machine-id must match UUID-derived machine-id"

  echo "PASS: kernel uuid machine-id generation strips hyphens cleanly"
}

run_test() {
  local name="$1"
  local test_tmp
  test_tmp="$(mktemp -d)"
  if (
    set -euo pipefail
    TEST_TMP_ROOT="$test_tmp"
    "$name"
  ); then
    PASS_COUNT=$((PASS_COUNT + 1))
  else
    FAIL_COUNT=$((FAIL_COUNT + 1))
  fi
  rm -rf "$test_tmp"
}

run_test test_machine_id_persists_and_restores_across_restarts
run_test test_host_state_layout_and_ephemeral_tmp
run_test test_launches_supervised_serve_without_pairing_logs
run_test test_reclaimed_stale_lock_allows_launch
run_test test_live_lock_refuses_launch_without_deleting_lock
run_test test_local_dead_lock_or_prior_boot_allows_launch
run_test test_corrupt_lock_refuses_launch
run_test test_dockerfile_contract
run_test test_persisted_host_env_loads_gh_token
run_test test_machine_id_from_kernel_uuid_strips_hyphens

echo "Summary: ${PASS_COUNT} passed, ${FAIL_COUNT} failed"
[[ "$FAIL_COUNT" -eq 0 ]]
