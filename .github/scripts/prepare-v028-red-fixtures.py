"""Restore only unrelated upstream-sync test fixtures in a historical RED tree.

Production sources and the selected behavioral oracle remain byte-identical.
The full candidate suite is retained for GREEN. Emit all fixture transitions.
"""
import argparse
import hashlib
import json
import re
import subprocess
from pathlib import Path

SYNC_BASE = '230a906f0353fa82224a5359d9f2112d20c36a54'

def git(tree, *args):
    return subprocess.check_output(['git', '-C', str(tree), *args])

def blob(data):
    return hashlib.sha256(data).hexdigest()

def prepare(tree, baseline, candidate, oracle):
    tree = Path(tree).resolve()
    candidates = git(tree, 'diff', '--name-only', SYNC_BASE, candidate, '--', 'backend/**/*_test.go').decode().splitlines()
    selected = re.compile(oracle)
    records = []
    for name in candidates:
        path = tree / name
        if not path.is_file():
            continue
        current = git(tree, 'show', candidate + ':' + name)
        if path.read_bytes() != current:
            continue  # Another explicitly audited overlay owns this file.
        tests = re.findall(rb'^func (Test\w+)\(', current, re.M)
        if any(selected.search(test.decode()) for test in tests):
            raise ValueError('refusing to replace selected behavioral oracle: ' + name)
        old = subprocess.run(['git', '-C', str(tree), 'show', baseline + ':' + name], capture_output=True)
        if old.returncode == 0:
            path.write_bytes(old.stdout)
            restored = blob(old.stdout)
        else:
            path.unlink()
            restored = 'absent'
        records.append({'path': name, 'candidate_sha256': blob(current), 'historical_sha256': restored})
    return {'baseline': baseline, 'candidate': candidate, 'selected_oracle': oracle,
            'scope': 'unrelated sync test fixtures only; no production edits', 'fixtures': records}

if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('tree'); parser.add_argument('baseline'); parser.add_argument('candidate'); parser.add_argument('oracle')
    args = parser.parse_args()
    print(json.dumps(prepare(args.tree, args.baseline, args.candidate, args.oracle), indent=2))
