#!/usr/bin/env bash
set -euo pipefail
workflow=".github/workflows/sync-registry-manifests.yml"
grep -Fxq '  contents: read' "$workflow"
if grep -Eq 'contents: write|pull-requests: write|id-token: write|secrets\.|private-key:|git push|gh pr (create|edit|merge|close)' "$workflow"; then
  echo "Inert sync may not access credentials or mutate remote state" >&2; exit 1
fi
[[ "$(grep -c 'persist-credentials: false' "$workflow")" == 3 ]]

if grep -Eq 'npm install|npx' "$workflow"; then
  echo 'Inert custody cannot use a mutable npm install' >&2; exit 1
fi
grep -Fq 'run: bash scripts/setup-registry-sync-schema-validator.sh' "$workflow"
grep -Fq 'ci --ignore-scripts --no-audit --no-fund' scripts/setup-registry-sync-schema-validator.sh
grep -Fq 'unset GH_TOKEN GITHUB_TOKEN' scripts/prepare-registry-sync-receipt.sh
grep -Fq 'env -i PATH="$PATH"' scripts/prepare-registry-sync-receipt.sh
grep -Fq '[[ "$AJV" == "$RUNNER_TEMP/registry-sync-schema-validator/node_modules/.bin/ajv"' scripts/prepare-registry-sync-receipt.sh
jq -e '.dependencies == {"ajv-cli":"5.0.0"}' scripts/registry-sync-schema-validator/package.json >/dev/null
jq -e '.lockfileVersion == 3 and .packages[""].dependencies == {"ajv-cli":"5.0.0"} and .packages["node_modules/ajv-cli"].version == "5.0.0" and ([.packages|to_entries[]|select(.key != "")| (.value.resolved|startswith("https://registry.npmjs.org/")) and (.value.integrity|startswith("sha512-"))]|all)' scripts/registry-sync-schema-validator/package-lock.json >/dev/null

# Exercise the actual preparation shell boundary with synthetic commands.
# No external API, downloaded executable, or remote mutation is used.
scratch="$(mktemp -d)"
trap 'rm -rf -- "$scratch"' EXIT
mkdir -p "$scratch/bin" "$scratch/repo/plugins/foo" "$scratch/repo/scripts" "$scratch/run/registry-sync-schema-validator/node_modules/.bin"
cp scripts/prepare-registry-sync-receipt.sh "$scratch/repo/scripts/"
printf '%s\n' '{"name":"foo","type":"external","version":"1.0.0","repository":"https://github.com/org/foo"}' > "$scratch/repo/plugins/foo/manifest.json"
cat > "$scratch/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$GH_TOKEN" == mock-read && "$*" == 'api repos/org/foo --jq .visibility' ]]
echo public
MOCK
cat > "$scratch/bin/wfctl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$*" == 'plugin registry-sync --plugin foo --target-version v1.0.0 --fix --report '* ]]; then
  [[ "$GH_TOKEN" == mock-read ]]
  printf '{}' > "$RUNNER_TEMP/registry-sync-operation.json"
else
  [[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
fi
MOCK
cat > "$scratch/bin/go" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" && -z "${ACTIONS_ID_TOKEN_REQUEST_TOKEN+x}" && -z "${NPM_TOKEN+x}" ]]
[[ "$GITHUB_REPOSITORY" == GoCodeAlone/workflow-registry && "$GITHUB_REF" == refs/heads/main ]]
printf '%s\n' PASS > "$TMPDIR/pure-go-reached"
MOCK
for step in validate-manifests categorize-manifests validate-templates; do
  printf '%s\n' '[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" && -x "$AJV" ]]' > "$scratch/repo/scripts/$step.sh"
done
cat > "$scratch/repo/scripts/build-index.sh" <<'MOCK'
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
mkdir -p "$REPO_ROOT/v1/plugins/foo"
cp "$REPO_ROOT/plugins/foo/manifest.json" "$REPO_ROOT/v1/plugins/foo/manifest.json"
printf '[{"name":"foo","version":"1.0.0"}]\n' > "$REPO_ROOT/v1/index.json"
MOCK
printf '#!/usr/bin/env bash\nexit 0\n' > "$scratch/run/registry-sync-schema-validator/node_modules/.bin/ajv"
chmod +x "$scratch/bin/"* "$scratch/run/registry-sync-schema-validator/node_modules/.bin/ajv"
(
  cd "$scratch/repo"
  env -i PATH="$scratch/bin:$PATH" HOME="$scratch" RUNNER_TEMP="$scratch/run" \
    AJV="$scratch/run/registry-sync-schema-validator/node_modules/.bin/ajv" PLUGIN=foo TARGET_VERSION=v1.0.0 \
    GITHUB_EVENT_NAME=workflow_dispatch GH_TOKEN=mock-read GITHUB_TOKEN=mock-read \
    ACTIONS_ID_TOKEN_REQUEST_TOKEN=mock-runtime NPM_TOKEN=mock-npm \
    GITHUB_REPOSITORY=GoCodeAlone/workflow-registry GITHUB_REPOSITORY_ID=1163950497 GITHUB_REPOSITORY_OWNER_ID=66024440 \
    GITHUB_REF=refs/heads/main GITHUB_SHA=fixture GITHUB_RUN_ID=1 GITHUB_RUN_ATTEMPT=1 GITHUB_WORKFLOW_REF=fixture \
    bash scripts/prepare-registry-sync-receipt.sh
)
[[ "$(cat "$scratch/run/pure-go-reached")" == PASS ]]
echo 'PASS: exact preparation read token allowed only for public discovery and released wfctl generation; local validation and pure-Go boundary credential-free'
