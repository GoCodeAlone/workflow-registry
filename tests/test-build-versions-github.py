"""Offline regression: run the real version/Pages builders with release fixtures."""
import copy
import json
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

ROOT = Path(__file__).resolve().parents[1]
REPO = 'https://github.com/GoCodeAlone/workflow-plugin-github'


def release(version):
    assets = []
    for family in ['github', 'workflow-plugin-github']:
        for platform in ['darwin', 'linux', 'windows']:
            for arch in ['amd64', 'arm64']:
                name = f'{family}-{platform}-{arch}.tar.gz'
                assets.append({'name': name, 'browser_download_url':
                    f'{REPO}/releases/download/v{version}/{name}',
                    'digest': 'sha256:' + ('a' if family == 'github' else 'b')*64})
    return {'tag_name': 'v'+version, 'draft': False, 'prerelease': False,
            'published_at': '2026-12-08T00:00:00Z', 'assets': assets}


class GithubRole(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        (self.root/'plugins/github').mkdir(parents=True)
        (self.root/'plugins/github/manifest.json').write_text(json.dumps(
            {'name': 'github', 'repository': REPO, 'version': '1.0.36'}))
        (self.root/'bin').mkdir()
        gh = self.root/'bin/gh'
        gh.write_text('#!/bin/sh\nexec cat "$FIXTURE_RELEASES"\n')
        gh.chmod(0o755)
        self.env = dict(os.environ, REPO_ROOT=str(self.root),
                        FIXTURE_RELEASES=str(self.root/'releases.json'),
                        PATH=str(self.root/'bin')+os.pathsep+os.environ['PATH'])
        self.output = self.root/'v1/plugins/github'

    def build(self, data):
        (self.root/'releases.json').write_text(json.dumps(data))
        return subprocess.run(['bash', str(ROOT/'scripts/build-versions.sh')],
                              env=self.env, capture_output=True, timeout=30)

    def test_both_families_and_older_valid_version_and_mirrors(self):
        self.assertEqual(self.build([release('1.0.36'), release('1.0.35')]).returncode, 0)
        versions = json.loads((self.output/'versions.json').read_text())['versions']
        self.assertEqual([v['version'] for v in versions], ['1.0.36','1.0.35'])
        for v in versions:
            self.assertEqual(len(v['downloads']), 6)
            self.assertEqual(len({(d['os'],d['arch']) for d in v['downloads']}),6)
            for d in v['downloads']:
                self.assertEqual(d['sha256'], 'b'*64)
                self.assertIn('/workflow-plugin-github-',d['url'])
        self.assertEqual(json.loads((self.output/'latest.json').read_text()),versions[0])
        subprocess.run(['bash',str(ROOT/'scripts/prepare-pages-artifact.sh')],
                       env=self.env, check=True, capture_output=True, timeout=10)
        for name in ['latest.json','versions.json']:
            expected=(self.output/name).read_bytes()
            for prefix in ['public/plugins/github','public/v1/plugins/github']:
                self.assertEqual((self.root/prefix/name).read_bytes(),expected)

    def test_invalid_roles_preserve_previous_outputs(self):
        self.assertEqual(self.build([release('1.0.36'), release('1.0.35')]).returncode,0)
        before={p.name:p.read_bytes() for p in self.output.iterdir()}
        for mutation in ['missing','duplicate','no_digest','wrong_url','cli_only']:
            with self.subTest(mutation=mutation):
                r=release('1.0.36')
                if mutation=='missing': r['assets'].pop()
                if mutation=='duplicate': r['assets'].append(copy.deepcopy(r['assets'][-1]))
                if mutation=='no_digest': r['assets'][-1]['digest']=None
                if mutation=='wrong_url': r['assets'][-1]['browser_download_url']+='-wrong'
                if mutation=='cli_only': r['assets']=r['assets'][:6]
                self.assertNotEqual(self.build([r,release('1.0.35')]).returncode,0)
                self.assertEqual({p.name:p.read_bytes() for p in self.output.iterdir()},before)

    def test_absent_current_or_stable_preserves_previous_outputs(self):
        current = release('1.0.36')
        self.assertEqual(self.build([current]).returncode, 0)
        before = {p.name:p.read_bytes() for p in self.output.iterdir()}
        draft = dict(current, draft=True)
        prerelease = dict(current, prerelease=True)
        for data in [[], [release('1.0.37')], [draft], [prerelease],
                     [prerelease, release('1.0.35')], [current, current],
                     [current, draft], [current, prerelease]]:
            with self.subTest(releases=data):
                result = self.build(data)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(b'lacks unique current and latest stable releases', result.stderr)
                self.assertEqual({p.name:p.read_bytes() for p in self.output.iterdir()}, before)

    def test_invalid_older_version_also_refuses_without_partial_latest(self):
        self.assertEqual(self.build([release('1.0.36'), release('1.0.35')]).returncode,0)
        before={p.name:p.read_bytes() for p in self.output.iterdir()}
        older=release('1.0.34'); older['assets']=older['assets'][:6]
        self.assertNotEqual(self.build([release('1.0.36'),older]).returncode,0)
        self.assertEqual({p.name:p.read_bytes() for p in self.output.iterdir()},before)



MIGRATION_REPO = 'https://github.com/GoCodeAlone/workflow-plugin-migrations'
MIGRATION_ROLES = {
    'workflow-plugin-migrations': (['darwin', 'linux', 'windows'], 'c'),
    'workflow-plugin-atlas-migrate': (['darwin', 'linux'], 'd'),
}


def migration_release(version):
    """The actual v0.4.1 asset naming/order: CLI, Atlas, then main plugin."""
    assets = []
    for family, platforms, digest in [
        ('workflow-migrate', ['darwin', 'linux'], 'a'),
        ('workflow-plugin-atlas-migrate', ['darwin', 'linux'], 'd'),
        ('workflow-plugin-migrations', ['darwin', 'linux', 'windows'], 'c'),
    ]:
        for platform in platforms:
            for arch in ['amd64', 'arm64']:
                name = f'{family}-{platform}-{arch}.tar.gz'
                assets.append({'name': name, 'browser_download_url':
                    f'{MIGRATION_REPO}/releases/download/v{version}/{name}',
                    'digest': 'sha256:' + digest*64})
    return {'tag_name': 'v'+version, 'draft': False, 'prerelease': False,
            'published_at': '2026-10-03T16:21:31Z', 'assets': assets}


class MigrationRoles(unittest.TestCase):
    def setUp(self):
        self.tmp = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmp.cleanup)
        self.root = Path(self.tmp.name)
        for name in MIGRATION_ROLES:
            directory = self.root/'plugins'/name
            directory.mkdir(parents=True)
            (directory/'manifest.json').write_text(json.dumps({
                'name': name, 'repository': MIGRATION_REPO, 'version': '0.4.1',
                'minEngineVersion': '0.87.0'}))
        (self.root/'bin').mkdir()
        gh = self.root/'bin/gh'
        gh.write_text('#!/bin/sh\nprintf x >> "$FIXTURE_CALLS"\nexec cat "$FIXTURE_RELEASES"\n')
        gh.chmod(0o755)
        self.env = dict(os.environ, REPO_ROOT=str(self.root),
                        FIXTURE_RELEASES=str(self.root/'releases.json'),
                        FIXTURE_CALLS=str(self.root/'calls'),
                        PATH=str(self.root/'bin')+os.pathsep+os.environ['PATH'])

    def build(self, releases):
        (self.root/'releases.json').write_text(json.dumps(releases))
        (self.root/'calls').write_text('')
        return subprocess.run(['bash', str(ROOT/'scripts/build-versions.sh')],
                              env=self.env, capture_output=True, timeout=30)

    def output(self, role):
        return self.root/'v1/plugins'/role

    def test_actual_three_roles_share_upstream_and_keep_legacy_role_versions(self):
        current = migration_release('0.4.1')
        self.assertEqual(len(current['assets']), 14)
        older = migration_release('0.3.12')
        legacy_partial = migration_release('0.1.1')
        legacy_partial['assets'] = legacy_partial['assets'][:4] + legacy_partial['assets'][-2:-1]
        legacy_cli = migration_release('0.1.0')
        legacy_cli['assets'] = legacy_cli['assets'][:4]
        result = self.build([current, older, legacy_partial, legacy_cli])
        self.assertEqual(result.returncode, 0, result.stderr.decode())
        self.assertEqual((self.root/'calls').read_text(), 'x')
        subprocess.run(['bash', str(ROOT/'scripts/prepare-pages-artifact.sh')],
                       env=self.env, check=True, capture_output=True, timeout=10)
        for role, (platforms, digest) in MIGRATION_ROLES.items():
            with self.subTest(role=role):
                versions = json.loads((self.output(role)/'versions.json').read_text())['versions']
                expected = ['0.4.1', '0.3.12']
                if role == 'workflow-plugin-migrations':
                    expected.append('0.1.1')
                self.assertEqual([v['version'] for v in versions], expected)
                for version in versions[:2]:
                    self.assertEqual({(d['os'],d['arch']) for d in version['downloads']},
                                     {(os,arch) for os in platforms for arch in ['amd64','arm64']})
                    self.assertEqual(len(version['downloads']), len(platforms)*2)
                    self.assertEqual(version['released'], current['published_at'])
                    self.assertEqual(version['minEngineVersion'], '0.87.0')
                    self.assertFalse(version['prerelease'])
                for version in versions:
                    for d in version['downloads']:
                        self.assertEqual(d['sha256'], digest*64)
                        self.assertIn('/'+role+'-', d['url'])
                if role == 'workflow-plugin-migrations':
                    self.assertEqual(len(versions[-1]['downloads']), 1)
                self.assertEqual(json.loads((self.output(role)/'latest.json').read_text()), versions[0])
                for filename in ['latest.json','versions.json']:
                    for prefix in ['public/plugins','public/v1/plugins']:
                        self.assertEqual((self.root/prefix/role/filename).read_bytes(),
                                         (self.output(role)/filename).read_bytes())

    def test_current_or_latest_invalid_role_refuses_without_replacing_affected_outputs(self):
        self.assertEqual(self.build([migration_release('0.4.1')]).returncode, 0)
        for role in MIGRATION_ROLES:
            for mutation in ['missing','duplicate','no_digest','wrong_url','other_role_only','older_current','older_duplicate']:
                with self.subTest(role=role,mutation=mutation):
                    before = {p.name:p.read_bytes() for p in self.output(role).iterdir()}
                    release = migration_release('0.4.2' if mutation == 'older_current' else '0.4.1')
                    older = migration_release('0.4.1' if mutation == 'older_current' else '0.3.12')
                    target = older if mutation in ['older_current','older_duplicate'] else release
                    idx=next(i for i,a in enumerate(target['assets']) if a['name'].startswith(role+'-'))
                    if mutation in ['missing','older_current']: target['assets'].pop(idx)
                    if mutation in ['duplicate','older_duplicate']: target['assets'].append(copy.deepcopy(target['assets'][idx]))
                    if mutation=='no_digest': target['assets'][idx]['digest']=None
                    if mutation=='wrong_url': target['assets'][idx]['browser_download_url']+='-wrong'
                    if mutation=='other_role_only': target['assets']=[a for a in target['assets'] if not a['name'].startswith(role+'-')]
                    self.assertNotEqual(self.build([release, older]).returncode, 0)
                    self.assertEqual({p.name:p.read_bytes() for p in self.output(role).iterdir()}, before)

    def test_absent_current_or_stable_preserves_both_previous_outputs(self):
        current = migration_release('0.4.1')
        self.assertEqual(self.build([current]).returncode, 0)
        before = {role: {p.name:p.read_bytes() for p in self.output(role).iterdir()}
                  for role in MIGRATION_ROLES}
        draft = dict(current, draft=True)
        prerelease = dict(current, prerelease=True)
        for data in [[], [migration_release('0.4.2')], [draft], [prerelease],
                     [prerelease, migration_release('0.3.12')], [current, current],
                     [current, draft], [current, prerelease]]:
            with self.subTest(releases=data):
                result = self.build(data)
                self.assertNotEqual(result.returncode, 0)
                self.assertIn(b'lacks unique current and latest stable releases', result.stderr)
                self.assertEqual({role: {p.name:p.read_bytes() for p in self.output(role).iterdir()}
                                  for role in MIGRATION_ROLES}, before)

    def test_atlas_windows_archive_is_not_a_supported_role(self):
        current = migration_release('0.4.1')
        asset = copy.deepcopy(current['assets'][4])
        asset['name'] = asset['name'].replace('-darwin-', '-windows-')
        asset['browser_download_url'] = asset['browser_download_url'].replace('-darwin-', '-windows-')
        current['assets'].append(asset)
        self.assertNotEqual(self.build([current]).returncode, 0)

if __name__ == '__main__': unittest.main()
