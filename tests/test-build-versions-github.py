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
        self.assertEqual(self.build([release('1.0.35')]).returncode,0)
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

    def test_invalid_older_version_also_refuses_without_partial_latest(self):
        self.assertEqual(self.build([release('1.0.35')]).returncode,0)
        before={p.name:p.read_bytes() for p in self.output.iterdir()}
        older=release('1.0.34'); older['assets']=older['assets'][:6]
        self.assertNotEqual(self.build([release('1.0.36'),older]).returncode,0)
        self.assertEqual({p.name:p.read_bytes() for p in self.output.iterdir()},before)


if __name__ == '__main__': unittest.main()
