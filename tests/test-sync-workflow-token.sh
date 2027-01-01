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

# Explicit public template mode is only the separately registered GitHub
# capability. All candidate outputs remain unreviewed and credential-free.
mkdir -p "$scratch/template-base/plugins/github" "$scratch/template-base/scripts"
cp scripts/prepare-registry-sync-receipt.sh "$scratch/template-base/scripts/"
cp "$scratch/repo/scripts/"{validate-manifests,categorize-manifests,validate-templates}.sh "$scratch/template-base/scripts/"
printf '%s\n' '{"name":"github","type":"external","version":"1.0.0","repository":"https://github.com/GoCodeAlone/workflow-plugin-github"}' > "$scratch/template-base/plugins/github/manifest.json"
printf 'fixture\n' > "$scratch/template-base/README.md"
cat > "$scratch/template-base/scripts/build-index.sh" <<'MOCK'
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
mkdir -p "$REPO_ROOT/v1/plugins/github"
cp "$REPO_ROOT/plugins/github/manifest.json" "$REPO_ROOT/v1/plugins/github/manifest.json"
printf '[{"name":"github","version":"2.3.4"}]\n' > "$REPO_ROOT/v1/index.json"
MOCK
cat > "$scratch/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$GH_TOKEN" == mock-read ]]
case "$*" in
  'api repos/GoCodeAlone/workflow-plugin-github --jq .visibility') echo public ;;
  'api repos/GoCodeAlone/workflow-plugin-github/git/commits/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')
    verified=true; [[ "${FAIL_SIGNATURE:-}" != 1 ]] || verified=false
    printf '{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","verification":{"verified":%s,"reason":"valid"}}\n' "$verified" ;;
  *) exit 97 ;;
esac
MOCK
cat > "$scratch/bin/wfctl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" && -z "${REVIEWED_V2_PINS+x}" ]]
if [[ "$*" == 'plugin registry-sync --template-source-v2 --plugin github --target-version v2.3.4 --fix --report '* ]]; then
  printf '{"schema":"registry-sync-operation.v2","plugin":"github","tag":"v2.3.4","source_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","release":{"immutable":true}}' > "$RUNNER_TEMP/registry-sync-operation.json"
  printf '%s\n' '{"name":"github","type":"external","version":"2.3.4","repository":"https://github.com/GoCodeAlone/workflow-plugin-github"}' > plugins/github/manifest.json
  if [[ "${EXTRA_DIFF:-}" == 1 ]]; then printf 'unreviewed\n' > unrelated.txt; fi
fi
MOCK
cat > "$scratch/bin/go" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" && -z "${REVIEWED_V2_PINS+x}" && -z "${ACTIONS_ID_TOKEN_REQUEST_TOKEN+x}" && -z "${NPM_TOKEN+x}" ]]
[[ "$#" == 8 && "$8" == "$TMPDIR/registry-sync-reviewed-v2-pins.json" && "$(cat "$8")" == '{"review":"independent fixture"}' ]]
printf '%s\n' PASS > "$TMPDIR/pure-go-reached"
MOCK
chmod +x "$scratch/bin/"*
(
  cd "$scratch/template-base"
  git init -q; git add .; git -c user.name=Fixture -c user.email=fixture@example.invalid commit -qm fixture
)
check_template() {
  local name="$1" mode="$2" pins="$3" plugin="$4" expected="$5" signature="${6:-0}" extra="${7:-0}" rc=0
  local run="$scratch/template-$name-run" repo="$scratch/template-$name-repo"
  cp -R "$scratch/template-base" "$repo"
  mkdir -p "$run/registry-sync-schema-validator/node_modules/.bin"
  cp "$scratch/run/registry-sync-schema-validator/node_modules/.bin/ajv" "$run/registry-sync-schema-validator/node_modules/.bin/ajv"
  (
    cd "$repo"
    env -i PATH="$scratch/bin:$PATH" HOME="$scratch" RUNNER_TEMP="$run" \
      AJV="$run/registry-sync-schema-validator/node_modules/.bin/ajv" PLUGIN="$plugin" TARGET_VERSION=v2.3.4 \
      REGISTRY_TEMPLATE_V2_MODE="$mode" REVIEWED_V2_PINS="$pins" FAIL_SIGNATURE="$signature" EXTRA_DIFF="$extra" \
      GITHUB_EVENT_NAME=workflow_dispatch GH_TOKEN=mock-read GITHUB_TOKEN=mock-read \
      ACTIONS_ID_TOKEN_REQUEST_TOKEN=mock-runtime NPM_TOKEN=mock-npm \
      GITHUB_REPOSITORY=GoCodeAlone/workflow-registry GITHUB_REPOSITORY_ID=1163950497 GITHUB_REPOSITORY_OWNER_ID=66024440 \
      GITHUB_REF=refs/heads/main GITHUB_SHA=fixture GITHUB_RUN_ID=1 GITHUB_RUN_ATTEMPT=1 GITHUB_WORKFLOW_REF=fixture \
      bash scripts/prepare-registry-sync-receipt.sh
  ) > "$run/output" 2>&1 || rc=$?
  [[ ! -e "$run/registry-sync-custody/receipt.json" ]]
  if [[ "$expected" == candidate ]]; then
    [[ "$rc" == 0 && ! -e "$run/pure-go-reached" && ! -e "$run/registry-sync-reviewed-v2-pins.json" ]]
    [[ "$(find "$run/registry-sync-unreviewed-candidate" -maxdepth 1 -type f -printf '%f\n' | sort)" == $'README.md\nmanifest.json\noperation.json' ]]
  elif [[ "$expected" == reviewed ]]; then
    [[ "$rc" == 0 && ! -e "$run/registry-sync-unreviewed-candidate" && "$(cat "$run/pure-go-reached")" == PASS ]]
  else
    [[ "$rc" != 0 && ! -e "$run/pure-go-reached" && ! -e "$run/registry-sync-unreviewed-candidate" ]]
  fi
  echo "PASS template $name"
}
check_template candidate candidate '' github candidate
check_template reviewed reviewed '{"review":"independent fixture"}' github reviewed
check_template missing-review reviewed '' github fail
check_template candidate-with-review candidate '{}' github fail
check_template off-with-review off '{}' github fail
check_template off-template off '' github fail
check_template other-plugin candidate '' foo fail
check_template unknown-route unknown '' github fail
check_template unsigned candidate '' github fail 1
check_template unrelated-diff candidate '' github fail 0 1

# Explicit private-catalog profile, for an independently confirmed PUBLIC
# source repository only. The existing generated per-plugin document remains
# private and its name is absent from the bulk index. No external calls.
mkdir -p "$scratch/private-base/plugins/foo" "$scratch/private-base/scripts"
cp scripts/prepare-registry-sync-receipt.sh "$scratch/private-base/scripts/"
cp "$scratch/repo/scripts/"{validate-manifests,categorize-manifests,validate-templates}.sh "$scratch/private-base/scripts/"
printf '%s\n' '{"name":"foo","type":"external","private":true,"license":"Proprietary","version":"1.0.0","repository":"https://github.com/org/foo"}' > "$scratch/private-base/plugins/foo/manifest.json"
cat > "$scratch/bin/gh" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ "$GH_TOKEN" == mock-read ]]
case "$*" in
  'api repos/org/foo --jq .visibility') echo "${MOCK_VISIBILITY:-public}" ;;
  'api repos/org/foo/git/commits/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa')
    [[ "${MOCK_UNSIGNED:-0}" == 0 ]] || exit 97
    printf '{"sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","verification":{"verified":true,"reason":"valid"}}\n' ;;
  *) exit 97 ;;
esac
MOCK
cat > "$scratch/bin/wfctl" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
if [[ "$*" == 'plugin registry-sync --plugin foo --target-version v1.0.1 --fix --report '* ]]; then
  [[ "$GH_TOKEN" == mock-read ]]
  printf '{"schema":"registry-sync-operation.v1","plugin":"foo","tag":"v1.0.1","source_sha":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","release":{"immutable":true}}' > "$RUNNER_TEMP/registry-sync-operation.json"
  jq --argjson private "${MOCK_POST_PRIVATE:-true}" '.version="1.0.1"|.private=$private' plugins/foo/manifest.json > successor.json
  mv successor.json plugins/foo/manifest.json
else
  [[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
fi
MOCK
cat > "$scratch/private-base/scripts/build-index.sh" <<'MOCK'
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" ]]
mkdir -p "$REPO_ROOT/v1/plugins/foo"
cp "$REPO_ROOT/plugins/foo/manifest.json" "$REPO_ROOT/v1/plugins/foo/manifest.json"
if [[ "${MOCK_LEAK:-0}" == 1 ]]; then
  printf '[{"name":"foo","version":"0.9.0"}]\n' > "$REPO_ROOT/v1/index.json"
else
  printf '[]\n' > "$REPO_ROOT/v1/index.json"
fi
MOCK
cat > "$scratch/bin/go" <<'MOCK'
#!/usr/bin/env bash
set -euo pipefail
[[ -z "${GH_TOKEN+x}" && -z "${GITHUB_TOKEN+x}" && -z "${ACTIONS_ID_TOKEN_REQUEST_TOKEN+x}" ]]
[[ "$REGISTRY_CATALOG_PROFILE" == private-public-source ]]
printf '%s\n' PASS > "$TMPDIR/pure-go-reached"
MOCK
chmod +x "$scratch/bin/"*
check_private_catalog() {
  local label="$1" profile="$2" visibility="$3" postprivate="$4" leak="$5" unsigned="$6" expected="$7" rc=0
  local run="$scratch/private-$label-run" repo="$scratch/private-$label-repo"
  cp -R "$scratch/private-base" "$repo"
  if [[ "$label" == matched-alias ]]; then
    jq '.name="alias"' "$repo/plugins/foo/manifest.json" > "$repo/alias.json"
    mv "$repo/alias.json" "$repo/plugins/foo/manifest.json"
  fi
  mkdir -p "$run/registry-sync-schema-validator/node_modules/.bin"
  cp "$scratch/run/registry-sync-schema-validator/node_modules/.bin/ajv" "$run/registry-sync-schema-validator/node_modules/.bin/ajv"
  (
    cd "$repo"
    env -i PATH="$scratch/bin:$PATH" HOME="$scratch" RUNNER_TEMP="$run" \
      AJV="$run/registry-sync-schema-validator/node_modules/.bin/ajv" PLUGIN=foo TARGET_VERSION=v1.0.1 \
      REGISTRY_CATALOG_PROFILE="$profile" MOCK_VISIBILITY="$visibility" MOCK_POST_PRIVATE="$postprivate" MOCK_LEAK="$leak" MOCK_UNSIGNED="$unsigned" \
      GITHUB_EVENT_NAME=workflow_dispatch GH_TOKEN=mock-read GITHUB_TOKEN=mock-read ACTIONS_ID_TOKEN_REQUEST_TOKEN=mock-runtime \
      GITHUB_REPOSITORY=GoCodeAlone/workflow-registry GITHUB_REPOSITORY_ID=1163950497 GITHUB_REPOSITORY_OWNER_ID=66024440 \
      GITHUB_REF=refs/heads/main GITHUB_SHA=fixture GITHUB_RUN_ID=1 GITHUB_RUN_ATTEMPT=1 GITHUB_WORKFLOW_REF=fixture \
      bash scripts/prepare-registry-sync-receipt.sh
  ) > "$run/output" 2>&1 || rc=$?
  if [[ "$expected" == pass ]]; then
    [[ "$rc" == 0 && "$(cat "$run/pure-go-reached")" == PASS ]]
  else
    [[ "$rc" != 0 && ! -e "$run/pure-go-reached" ]]
  fi
  echo "PASS private catalog $label"
}
check_private_catalog exact private-public-source public true 0 0 pass
check_private_catalog default-public public public true 0 0 fail
check_private_catalog unknown unknown public true 0 0 fail
check_private_catalog source-private private-public-source private true 0 0 fail
check_private_catalog flipped-metadata private-public-source public false 0 0 fail
check_private_catalog bulk-leak private-public-source public true 1 0 fail
check_private_catalog matched-alias private-public-source public true 0 0 fail
check_private_catalog unsigned private-public-source public true 0 1 fail
