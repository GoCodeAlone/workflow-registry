#!/usr/bin/env bash
# Trusted main identity is checked before any proposal preparation.
set -euo pipefail
[[ "$GITHUB_REPOSITORY" == GoCodeAlone/workflow-registry && "$GITHUB_REPOSITORY_ID" == 1163950497 &&
   "$GITHUB_REPOSITORY_OWNER_ID" == 66024440 && "$GITHUB_REF" == refs/heads/main &&
   "$GITHUB_SHA" =~ ^[0-9a-f]{40}$ ]]
[[ "$(git rev-parse HEAD)" == "$GITHUB_SHA" ]]
if ! observed="$(gh api repos/GoCodeAlone/workflow-registry/commits/main --jq '[.sha,.commit.tree.sha,.commit.verification.verified,.commit.verification.reason]|@tsv' 2>/dev/null)"; then
  echo '::error::Cannot verify signed Registry main' >&2; exit 1
fi
[[ "$observed" == "$GITHUB_SHA"$'\t'"$(git rev-parse 'HEAD^{tree}')"$'\ttrue\tvalid' ]]
