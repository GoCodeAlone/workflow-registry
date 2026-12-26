#!/usr/bin/env bash
# Use the exact reviewed npm dependency graph, not mutable global/npx install.
# No lifecycle programs are executed, and no repository credential is present.
set -euo pipefail
unset GH_TOKEN GITHUB_TOKEN NPM_TOKEN NODE_AUTH_TOKEN
dir="$RUNNER_TEMP/registry-sync-schema-validator"
mkdir -m 0700 "$dir"
cp scripts/registry-sync-schema-validator/package{,-lock}.json "$dir/"
# npm ci enforces the locked versions/integrity and refuses package mismatch.
touch "$dir/user.npmrc" "$dir/global.npmrc"
env -i PATH="$PATH" HOME="$HOME" TMPDIR="$RUNNER_TEMP" npm --prefix "$dir" --userconfig "$dir/user.npmrc" --globalconfig "$dir/global.npmrc" ci --ignore-scripts --no-audit --no-fund --registry=https://registry.npmjs.org/ --strict-ssl=true
cmp -s scripts/registry-sync-schema-validator/package-lock.json "$dir/package-lock.json"
ajv="$dir/node_modules/.bin/ajv"
[[ -x "$ajv" ]]
printf 'AJV=%s\n' "$ajv" >> "$GITHUB_ENV"
