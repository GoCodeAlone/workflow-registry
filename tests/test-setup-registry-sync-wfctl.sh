#!/usr/bin/env bash
# Offline version/custody regression of the actual installer shell boundary.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
script="$PWD/scripts/setup-registry-sync-wfctl.sh"
root=$(mktemp -d)
trap 'rm -rf -- "$root"' EXIT
mkdir -p "$root/bin"
# Only fixtures use mocked transport/checksums. Production pins stay literal
# and the separate bad-checksum case uses the actual sha256sum executable.
cat > "$root/bin/curl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$#" == 8 && "$1" == -fsSL && "$2" == --retry && "$3" == 5 && "$4" == --retry-delay && "$5" == 2 && "$6" == -o ]]
case "$8" in
  https://github.com/GoCodeAlone/workflow/releases/download/v0.95.1/wfctl-linux-amd64)
    cp "$FIXTURES/wfctl" "$7" ;;
  https://github.com/GoCodeAlone/workflow/releases/download/v0.95.1/checksums.txt)
    cp "$FIXTURES/checksums.txt" "$7" ;;
  *) exit 97 ;;
esac
MOCK
cat > "$root/bin/sha256sum" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$*" == '-c -' ]]
if [[ "$TEST_MODE" == checksum_bad ]]; then exec "$REAL_SHA256SUM" "$@"; fi
asset='0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c  wfctl-linux-amd64'
checksum='c7ab2d12861411ec7add51675dd6da8ae2e8c8b4c57d21c38ade65d5bb518dce  checksums.txt'
lines=$(cat)
if [[ "$lines" == "$checksum"$'\n'"$asset" ]]; then
  printf '%s\n' manifest_and_asset >> "$CALLS"
elif [[ "$lines" == "$asset" ]]; then
  printf '%s\n' release_asset >> "$CALLS"
else
  exit 97
fi
MOCK
cat > "$root/wfctl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$*" == version ]]
printf '%s\n' "version:${WFCTL_NO_UPDATE_CHECK:-unset}" >> "$CALLS"
case "$TEST_MODE" in
  stderr) printf '%s\n' v0.95.1 >&2 ;;
  stdout) printf '%s\n' v0.95.1 ;;
  update_notice)
    if [[ "${WFCTL_NO_UPDATE_CHECK:-}" != 1 ]]; then printf '%s\n' 'update notice' >&2; fi
    printf '%s\n' v0.95.1 >&2 ;;
  wrong) printf '%s\n' v0.94.0 >&2 ;;
  substring) printf '%s\n' v0.95.10 ;;
  contaminated) printf '%s\n' v0.95.1 'UNTRUSTED_VERSION_OUTPUT_CANARY' ;;
  mixed) printf '%s\n' v0.95.1; printf '%s\n' 'UNTRUSTED_VERSION_OUTPUT_CANARY' >&2 ;;
  no_output) : ;;
  command_failure) printf '%s\n' v0.95.1; exit 7 ;;
  checksum_bad) exit 97 ;;
  *) exit 97 ;;
esac
MOCK
printf '%s\n' '0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c  wfctl-linux-amd64' > "$root/checksums.txt"
chmod +x "$root/bin/"* "$root/wfctl"
real_sha256sum=$(command -v sha256sum)
failures=0
check() {
  local mode="$1" expected="$2" rc=0 run="$root/$1"
  mkdir -p "$run"
  : > "$run/path"; : > "$run/calls"
  env -i PATH="$root/bin:$PATH" HOME="$root" RUNNER_TEMP="$run" GITHUB_PATH="$run/path" \
    FIXTURES="$root" CALLS="$run/calls" TEST_MODE="$mode" REAL_SHA256SUM="$real_sha256sum" \
    bash "$script" > "$run/output" 2>&1 || rc=$?
  local calls
  calls=$(cat "$run/calls")
  if [[ "$mode" == checksum_bad ]]; then
    [[ "$rc" != 0 && ! -s "$run/path" && ! -e "$run/wfctl-bin/wfctl" && -z "$calls" ]] || { echo "FAIL $mode (checksum rejection)"; failures=$((failures+1)); return; }
  elif [[ "$expected" == pass ]]; then
    [[ "$rc" == 0 && "$(cat "$run/path")" == "$run/wfctl-bin" && "$calls" == $'manifest_and_asset\nrelease_asset\nversion:1' ]] || { echo "FAIL $mode (rc=$rc)"; failures=$((failures+1)); return; }
  else
    [[ "$rc" != 0 && ! -s "$run/path" && "$calls" == $'manifest_and_asset\nrelease_asset\nversion:1' ]] || { echo "FAIL $mode (rc=$rc)"; failures=$((failures+1)); return; }
  fi
  if grep -Fq UNTRUSTED_VERSION_OUTPUT_CANARY "$run/output"; then echo "FAIL $mode (raw child output)"; failures=$((failures+1)); return; fi
  echo "PASS $mode"
}
check stderr pass
check stdout pass
check update_notice pass
check wrong fail
check substring fail
check contaminated fail
check mixed fail
check no_output fail
check command_failure fail
check checksum_bad fail
((failures == 0))
