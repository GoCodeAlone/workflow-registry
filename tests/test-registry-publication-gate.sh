#!/usr/bin/env bash
# Both PR admission and immutable-main Pages publication must depend on the
# same complete registry validation, without automation requesting auto-merge.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")/.."
python3 - <<'PYTEST'
from pathlib import Path
import os
import re
import subprocess
import textwrap

root = Path('.github/workflows')
validate = (root / 'validate.yml').read_text()
pages = (root / 'build-pages.yml').read_text()
sync = (root / 'sync-registry-manifests.yml').read_text()

# Keep this static graph check independent of additional YAML tooling. Actionlint
# validates the workflow syntax; this verifies its specific security contract.
def jobs(workflow):
    parts = re.split(r'(?m)^  ([a-z][a-z0-9-]+):\s*$', workflow.split('\njobs:\n', 1)[1])
    return dict(zip(parts[1::2], parts[2::2]))

assert '\n  pull_request:\n    branches: [main]' in validate
assert '\n  workflow_call:' in validate
assert '\n  push:' not in validate, 'main validation runs once via the Pages caller'
checks = jobs(validate)
mandatory = ['validate-manifests', 'validate-core-manifests', 'validate-templates', 'validate-index-projection']
assert set(checks) == set(mandatory + ['registry-validation'])
for job in mandatory:
    assert '\n          ref: ${{ github.sha }}\n' in checks[job], job
    assert 'continue-on-error:' not in checks[job], job
gate = checks['registry-validation']
assert '\n    name: Registry validation\n' in gate
assert '\n    if: always()\n' in gate
assert '\n    needs: [' + ', '.join(mandatory) + ']\n' in gate
# Execute the actual aggregate shell body. All not-success states, including
# an empty/missing result, must fail closed one at a time.
variables = ['MANIFEST_RESULT', 'CORE_RESULT', 'TEMPLATE_RESULT', 'PROJECTION_RESULT']
for name, check in zip(variables, mandatory):
    assert f'          {name}: ${{{{ needs.{check}.result }}}}' in gate
body = textwrap.dedent(gate.split('        run: |\n', 1)[1])
base = dict.fromkeys(variables, 'success')
assert subprocess.run(['bash', '-c', body], env={**os.environ, **base}, capture_output=True).returncode == 0
for name in variables:
    for result in ['failure', 'cancelled', 'skipped', '']:
        assert subprocess.run(['bash', '-c', body], env={**os.environ, **base, name: result}, capture_output=True).returncode != 0, (name, result)

pub = jobs(pages)
for trigger in ['push', 'repository_dispatch', 'schedule', 'workflow_dispatch']:
    assert re.search(rf'(?m)^  {trigger}:', pages.split('\njobs:\n', 1)[0]), trigger
assert "\n    if: github.ref == 'refs/heads/main'\n" in pub['validate']
assert '\n    uses: ./.github/workflows/validate.yml\n' in pub['validate']
assert '\n    needs: validate\n' in pub['build']
assert '\n          ref: ${{ github.sha }}\n' in pub['build']
assert '\n    needs: build\n' in pub['deploy']
for job in ['build', 'deploy']:
    assert not re.search(r'(?m)^    if:', pub[job]), 'default success gating must not be overridden'
assert 'continue-on-error:' not in pub['validate']
assert not re.search(r'(?m)^\s+gh pr merge\b', sync), 'sync must propose, not merge'
assert 'Independent review of the exact PR and successful Registry validation are required before merge.' in sync
print('PASS: stable PR aggregate rejects failed/skipped/cancelled/missing results; immutable main publication reuses it on every trigger; sync remains inert and cannot merge')
PYTEST
