#!/usr/bin/env bash
# Core inspection compiles the checked-out Workflow module. Its go.mod owns
# the toolchain requirement; a registry-local version pin can silently age out.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
python3 - <<'PYTEST'
from pathlib import Path
import re

for name in ("sync-registry-manifests.yml", "validate.yml"):
    text = (Path(".github/workflows") / name).read_text()
    if name == "sync-registry-manifests.yml":
        text = text.split("\n  inert-receipt:", 1)[0]
    else:
        text = text.split("\n  validate-core-manifests:", 1)[1].split("\n  validate-templates:", 1)[0]
    steps = re.split(r"(?m)^      - ", text)[1:]
    go_steps = [s for s in steps if "uses: actions/setup-go@" in s]
    assert len(go_steps) == 1, f"{name}: expected one Go setup step"
    setup = go_steps[0]
    assert re.search(r"(?m)^          go-version-file: ['\"]?_workflow/go\.mod['\"]?\s*$", setup), (
        f"{name}: core inspector must select Go from _workflow/go.mod, not a stale registry pin"
    )
    assert not re.search(r"(?m)^          go-version:", setup), f"{name}: go-version overrides the module requirement"
    assert re.search(r"(?m)^        id: go\s*$", setup), f"{name}: expose selected Go version for cache identity"
    caches = [s for s in steps if "uses: actions/cache@" in s]
    assert len(caches) == 1, f"{name}: expected one Go cache step"
    cache = caches[0]
    prefix = "${{ runner.os }}-go-${{ steps.go.outputs.go-version }}-"
    assert f"key: {prefix}${{{{ hashFiles('_workflow/go.sum') }}}}" in cache, f"{name}: cache key must use resolved Go version"
    assert f"restore-keys: |\n            {prefix}" in cache, f"{name}: restore key must use resolved Go version"
    if name == "validate.yml":
        workflow_checkout = [s for s in steps if "repository: GoCodeAlone/workflow" in s]
        assert len(workflow_checkout) == 1
        assert "\n          ref: 180bff22c9b1740da8c55d1d0a987f21647b2034 # Workflow v0.96.0\n" in workflow_checkout[0], "validate the exact released Workflow source, not mutable main"
        assert "\n          persist-credentials: false\n" in workflow_checkout[0]
        installer = [s for s in steps if "uses: GoCodeAlone/setup-wfctl@" in s]
        assert len(installer) == 1, "validation must reuse the pinned setup action"
        assert "uses: GoCodeAlone/setup-wfctl@dd1e5d6f7f99223faa871c913f9b14f9165cdbac # v1.2.0" in installer[0]
        assert "\n          version: v0.96.0\n" in installer[0]
        assert "\n          expected-sha256: 2cde5bb86f5cede58cdf328b964d90503e2e8137c71b25b4af619e62f6c48d80\n" in installer[0]
        assert "\n          install-dir: ${{ runner.temp }}/wfctl-bin\n" in installer[0]
        assert "\n          token: ''\n" in installer[0], "no ambient credential for the public release"
        assert "curl " not in text and "go install " not in text, "no alternate CLI download/execution path"
        assert 'run: WFCTL_NO_UPDATE_CHECK=1 "${RUNNER_TEMP}/wfctl-bin/wfctl" plugin registry-sync core --registry-dir . --workflow-repo "$GITHUB_WORKSPACE/_workflow"' in text
        assert 'run: WFCTL_NO_UPDATE_CHECK=1 "${RUNNER_TEMP}/wfctl-bin/wfctl" plugin registry-sync readme --check --registry-dir .' in text
        assert " --fix" not in text, "validation must remain dry-run"
        print("PASS: validation uses exact released Workflow source and independently pinned CLI in a read-only dry-run")
    print(f"PASS: {name} follows Workflow's Go requirement and isolates its cache")
PYTEST
