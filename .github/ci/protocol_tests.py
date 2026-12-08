"""Run current-head tests behind the protocol tags formerly spread across issue workflows."""
import argparse
import json
from pathlib import Path
import re
import subprocess

from go_tests import BACKEND, run_command

SUITES = {
    'ownership': ['ownerconflict', 'ownerdiagnostics', 'plaintextowner',
                  'followupcapture', 'inheritedmodel', 'recoveryinputshare',
                  'unsentdelta', 'continuationmissing', 'historyshapes'],
    'transport': ['bridgewarmup', 'httpprojection', 'issue1077', 'issue1084history',
                  'issue1085', 'issue905', 'issue905pool', 'issue917pg',
                  'lossyprotocol', 'recoverydisplay', 'retrydeadline'],
    'request-proxy': ['bps_request_integration'],
}
PACKAGES = ['./internal/service', './internal/handler', './internal/repository']


def packages(tags):
    raw = subprocess.check_output(['go', 'list', '-json', '-tags=' + tags, *PACKAGES],
                                  cwd=BACKEND, text=True)
    decoder = json.JSONDecoder()
    result = {}
    while raw.strip():
        row, end = decoder.raw_decode(raw.lstrip())
        result[row['ImportPath']] = row
        raw = raw.lstrip()[end:]
    return result


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('suite', choices=SUITES)
    parser.add_argument('--output', type=Path, required=True)
    args = parser.parse_args()
    args.output.mkdir(parents=True, exist_ok=True)
    tags = ','.join(['unit', *SUITES[args.suite]])
    base = packages('unit')
    selected = packages(tags)
    report = []
    status = 0
    for package, row in selected.items():
        files = sorted(set(row.get('TestGoFiles', []) + row.get('XTestGoFiles', [])) -
                       set(base[package].get('TestGoFiles', []) + base[package].get('XTestGoFiles', [])))
        tests = sorted({name for filename in files for name in re.findall(
            r'^func (Test\w+)\(t \*testing\.T\)',
            (Path(row['Dir']) / filename).read_text(), re.MULTILINE)})
        if not tests:
            continue
        result = run_command(['go', 'test', '-race', '-p=2', '-json', '-tags=' + tags,
                              package, '-run=^(' + '|'.join(tests) + ')$',
                              '-count=1', '-timeout=15m'], args.output, package.rsplit('/', 1)[-1])
        passed = {e.get('Test') for e in result['events'] if e['Action'] == 'pass'}
        missing = sorted(set(tests) - passed)
        result.update(files=files, tests=tests, missing_pass=missing)
        report.append(result)
        status |= int(result['exit_code'] != 0 or bool(missing))
        if missing:
            print('Tests without a pass result:', ', '.join(missing), flush=True)
    (args.output / 'manifest.json').write_text(json.dumps(report, indent=2) + '\n')
    if not report:
        raise RuntimeError('No protocol tests discovered')
    return status


if __name__ == '__main__':
    raise SystemExit(main())
