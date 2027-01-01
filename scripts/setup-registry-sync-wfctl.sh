#!/usr/bin/env bash
# Qualified release identity and exact asset digests; no ambient credential.
set -euo pipefail
install_dir="${RUNNER_TEMP}/wfctl-bin"
work_dir="$(mktemp -d "${RUNNER_TEMP}/wfctl-download.XXXXXXXX")"
trap 'rm -rf -- "$work_dir"' EXIT
mkdir -p "$install_dir"
mode="${REGISTRY_TEMPLATE_V2_MODE:-off}"
profile="${REGISTRY_CATALOG_PROFILE:-public}"
plugin="${PLUGIN:-}"
case "$profile" in
  public|private-public-source) ;;
  *) echo '::error::Unknown catalog profile' >&2; exit 1 ;;
esac
case "$mode:$profile:$plugin" in
  off:*:workflow-plugin-agent) echo '::error::Registered private template requires explicit template mode' >&2; exit 1 ;;
  off:public:*|off:private-public-source:*)
    version=v0.95.1
    checksum_sha=c7ab2d12861411ec7add51675dd6da8ae2e8c8b4c57d21c38ade65d5bb518dce
    asset_sha=0cfe81a03163171e69791b9d52ef2836e274d9e0e713f9c476bd295b02834b1c ;;
  candidate:public:github|reviewed:public:github)
    version=v0.100.0
    checksum_sha=6906fb7a0455a908f12cb5aa813ecd2dab39544f02120b9164282a55fccfeb77
    asset_sha=4b853391c744a652f71386d47a4ca47603fb376b990f50c2a5c13da54a63e3a4 ;;
  candidate:private-public-source:workflow-plugin-agent|reviewed:private-public-source:workflow-plugin-agent)
    version=v0.101.2
    checksum_sha=8822f2825b0dfcf4b5d2fe03fb929009552cf7ee186d280eb99c2067fddf66f8
    asset_sha=b056b9eb1f8a0f75dca7f8037e5337c81fc806281e9da235544251d929afdead ;;
  *) echo '::error::Unapproved registry sync mode or profile' >&2; exit 1 ;;
esac
url="https://github.com/GoCodeAlone/workflow/releases/download/$version"
curl -fsSL --retry 5 --retry-delay 2 -o "$work_dir/wfctl-linux-amd64" "$url/wfctl-linux-amd64"
curl -fsSL --retry 5 --retry-delay 2 -o "$work_dir/checksums.txt" "$url/checksums.txt"
(
  cd "$work_dir"
  printf '%s\n' "$checksum_sha  checksums.txt" "$asset_sha  wfctl-linux-amd64" | sha256sum -c -
  grep ' wfctl-linux-amd64$' checksums.txt | sha256sum -c -
)
install -m 0755 "$work_dir/wfctl-linux-amd64" "$install_dir/wfctl"
# The pinned CLI emits its version on stderr; do not let asynchronous update
# notices, a substring match, or a failed version command authorize PATH use.
if ! actual_version="$(WFCTL_NO_UPDATE_CHECK=1 "$install_dir/wfctl" version 2>&1)" || [[ "$actual_version" != "$version" ]]; then
  echo '::error::verified wfctl version did not match qualified version' >&2
  exit 1
fi
printf 'Verified wfctl %s\n' "$actual_version"
printf '%s\n' "$install_dir" >> "$GITHUB_PATH"
