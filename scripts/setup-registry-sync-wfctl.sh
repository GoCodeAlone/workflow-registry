#!/usr/bin/env bash
# Qualified release identity and exact asset digests; no ambient credential.
set -euo pipefail
install_dir="${RUNNER_TEMP}/wfctl-bin"
work_dir="$(mktemp -d "${RUNNER_TEMP}/wfctl-download.XXXXXXXX")"
trap 'rm -rf -- "$work_dir"' EXIT
mkdir -p "$install_dir"
url=https://github.com/GoCodeAlone/workflow/releases/download/v0.95.1
curl -fsSL --retry 5 --retry-delay 2 -o "$work_dir/wfctl-linux-amd64" "$url/wfctl-linux-amd64"
curl -fsSL --retry 5 --retry-delay 2 -o "$work_dir/checksums.txt" "$url/checksums.txt"
(
  cd "$work_dir"
  printf '%s\n' 'c7ab2d12861411ec7add51675dd6da8ae2e8c8b4c57d21c38ade65d5bb518dce  checksums.txt' '0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c  wfctl-linux-amd64' | sha256sum -c -
  grep ' wfctl-linux-amd64$' checksums.txt | sha256sum -c -
)
install -m 0755 "$work_dir/wfctl-linux-amd64" "$install_dir/wfctl"
"$install_dir/wfctl" version | grep -F '0.95.1'
printf '%s\n' "$install_dir" >> "$GITHUB_PATH"
