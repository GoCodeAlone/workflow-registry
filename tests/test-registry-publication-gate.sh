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

# Only a Registry main push may reach production Pages. Release events and
# periodic/manual discovery remain in the separately inert sync workflow.
# Exact workflow graph assertions; no simulation of GitHub's scheduler.
validate_condition = "github.event_name == 'push' && github.ref == 'refs/heads/main' && github.repository == 'GoCodeAlone/workflow-registry'"
deploy_condition = 'success() && ' + validate_condition

def check_publication_authority(pages, sync):
    triggers = pages.split('\non:\n', 1)[1].split('\npermissions:\n', 1)[0].rstrip('\n')
    assert triggers == '  push:\n    branches: [main]', 'Pages must trigger only on main pushes'
    pub = jobs(pages)
    assert set(pub) == {'validate', 'build', 'deploy'}
    assert '\n    if: ' + validate_condition + '\n' in pub['validate'], 'exact validation event/ref/repo guard'
    assert '\n    uses: ./.github/workflows/validate.yml\n' in pub['validate']
    assert '\n    needs: validate\n' in pub['build']
    assert '\n          ref: ${{ github.sha }}\n' in pub['build']
    assert not re.search(r'(?m)^    if:', pub['build']), 'default success gating must not be overridden'
    assert '\n    needs: build\n' in pub['deploy']
    assert '\n    if: ' + deploy_condition + '\n' in pub['deploy'], 'exact success/event/ref/repo deployment guard'
    assert all('continue-on-error:' not in job for job in pub.values())
    assert '\n  repository_dispatch:\n    types: [plugin-release, workflow-release]\n' in sync
    assert '\n  schedule:\n' in sync and '\n  workflow_dispatch:\n' in sync, 'read-only discovery/receipt retained'
    assert '\npermissions:\n  contents: read\n' in sync
    assert not re.search(r'(?m)^\s+(?:contents|pull-requests|pages|id-token): write\s*$', sync), 'sync must not receive write authority'
    assert not re.search(r'(?m)^\s+gh pr merge\b', sync), 'sync must propose, not merge'
    assert 'actions/deploy-pages@' not in sync
    assert 'Independent review of the exact PR and successful Registry validation are required before merge.' in sync

check_publication_authority(pages, sync)
# Reject concrete one-change regressions against the actual accepted sources.
# Each mutation must change input and fail, rather than silently vacuously pass.
mutations = [
    ('release dispatch', pages.replace('    branches: [main]', '    branches: [main]\n  repository_dispatch:\n    types: [plugin-release]', 1), sync),
    ('scheduled deploy', pages.replace('    branches: [main]', "    branches: [main]\n  schedule:\n    - cron: '0 6 * * *'", 1), sync),
    ('manual deploy', pages.replace('    branches: [main]', '    branches: [main]\n  workflow_dispatch: {}', 1), sync),
    ('other branch', pages.replace('    branches: [main]', '    branches: [main, other]', 1), sync),
    ('validate guard weakened', pages.replace('    if: ' + validate_condition, "    if: github.ref == 'refs/heads/main'", 1), sync),
    ('deploy guard weakened', pages.replace('    if: ' + deploy_condition, '    if: always()', 1), sync),
    ('deploy dependency removed', pages.replace('    needs: build\n', '', 1), sync),
    ('sync release trigger removed', pages, sync.replace('types: [plugin-release, workflow-release]', 'types: [workflow-release]', 1)),
    ('sync write authority', pages, sync.replace('  contents: read', '  contents: write', 1)),
    ('sync deploy action', pages, sync + '\n        uses: actions/deploy-pages@v5\n'),
]
for label, candidate_pages, candidate_sync in mutations:
    assert (candidate_pages, candidate_sync) != (pages, sync), label
    try:
        check_publication_authority(candidate_pages, candidate_sync)
    except AssertionError:
        pass
    else:
        raise AssertionError('unsafe publication mutation accepted: ' + label)

print('PASS: stable PR aggregate rejects failed/skipped/cancelled/missing results; only a Registry main push may reach Pages via complete validation; release/schedule/manual sync remains inert; 10 publication mutations refused')
PYTEST
