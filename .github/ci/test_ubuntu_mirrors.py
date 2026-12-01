"""Exercise CI mirror failover without network access or system apt changes."""
import os
from pathlib import Path
import subprocess
import tempfile
import unittest

SCRIPT = Path(__file__).resolve().parents[1] / 'scripts/ci-ubuntu-mirrors.sh'


class UbuntuMirrorTests(unittest.TestCase):
    def run_fixture(self, fail='', actions='true'):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            apt = root / 'apt'
            (apt / 'sources.list.d').mkdir(parents=True)
            source = apt / 'sources.list.d/ubuntu.sources'
            original = ('Types: deb\nURIs: mirror+file:/etc/apt/apt-mirrors.txt\n'
                        'Suites: noble noble-updates\nComponents: main universe\n'
                        'Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n\n'
                        'Types: deb\nURIs: mirror+file:/etc/apt/apt-security-mirrors.txt\n'
                        'Suites: noble-security\nComponents: main universe\n'
                        'Signed-By: /usr/share/keyrings/ubuntu-archive-keyring.gpg\n')
            source.write_text(original)
            extra = apt / 'sources.list.d/vendor.list'
            extra.write_text('deb [signed-by=/vendor.gpg] https://vendor.example stable main\n')
            (apt / 'apt-mirrors.txt').write_text('old mirror\n')
            (apt / 'apt-security-mirrors.txt').write_text('old security mirror\n')
            commands = root / 'bin'
            commands.mkdir()
            curl = commands / 'curl'
            curl.write_text('#!/usr/bin/env python3\nimport os,sys\n'
                            'url=sys.argv[-1]\n'
                            'with open(os.environ["CURL_LOG"],"a") as f:f.write(url+"\\n")\n'
                            'failed=os.environ.get("FAIL_MIRROR", "")\n'
                            'sys.exit(22 if failed and (failed=="all" or failed in url) else 0)\n')
            sudo = commands / 'sudo'
            sudo.write_text('#!/bin/sh\nexec "$@"\n')
            curl.chmod(0o755)
            sudo.chmod(0o755)
            log = root / 'calls'
            env = os.environ | {'PATH': str(commands) + os.pathsep + os.environ['PATH'],
                                'GITHUB_ACTIONS': actions, 'SUB2API_CI_APT_DIR': str(apt),
                                'SUB2API_CI_UBUNTU_CODENAME': 'noble',
                                'FAIL_MIRROR': fail, 'CURL_LOG': str(log)}
            result = subprocess.run(['bash', str(SCRIPT)], env=env, capture_output=True, text=True)
            return (result, original, source.read_text(), extra.read_text(),
                    log.read_text().splitlines() if log.exists() else [])

    def test_selects_complete_mirror_and_preserves_signatures(self):
        result, original, updated, vendor, calls = self.run_fixture()
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 3)
        self.assertEqual(updated.count('https://mirrors.mit.edu/ubuntu'), 2)
        self.assertEqual(updated.count('Signed-By:'), original.count('Signed-By:'))
        self.assertIn('https://vendor.example', vendor)
        self.assertNotIn('mirror+file:', updated)
        self.assertNotIn('trusted=yes', updated)

    def test_missing_security_suite_falls_back_for_all_suites(self):
        result, _, updated, _, calls = self.run_fixture('mit.edu/ubuntu/dists/noble-security')
        self.assertEqual(result.returncode, 0, result.stderr)
        self.assertEqual(len(calls), 6)
        self.assertEqual(updated.count('https://azure.archive.ubuntu.com/ubuntu'), 2)
        self.assertNotIn('mit.edu', updated)

    def test_all_unreachable_preserves_sources_and_fails(self):
        result, original, updated, _, calls = self.run_fixture('all')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(updated, original)
        self.assertEqual(len(calls), 3)

    def test_outside_ci_does_not_probe_or_mutate(self):
        result, original, updated, _, calls = self.run_fixture(actions='false')
        self.assertNotEqual(result.returncode, 0)
        self.assertEqual(updated, original)
        self.assertEqual(calls, [])


if __name__ == '__main__':
    unittest.main()
