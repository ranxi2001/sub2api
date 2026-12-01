#!/usr/bin/env python3
"""Fail closed unless complete Go JSONL proves the named threshold behavior."""

from collections import Counter, defaultdict
import json
from pathlib import Path
import re
import sys


PACKAGE = "github.com/Wei-Shaw/sub2api/internal/repository"
TEST = "TestIssue1093CNThresholdHistoricalOracle"
TESTS = {TEST, f"{TEST}/deepseek", f"{TEST}/kimi"}
MARKER = "ISSUE1093_CN_THRESHOLD_MISSING: fresh official CN zero must drive the CNY zero threshold"
FORBIDDEN = re.compile(
    r"panic:|runtime error:|fatal error:|WARNING: DATA RACE|race detected|"
    r"timed out|context deadline exceeded|build failed|setup failed|undefined:|"
    r"syntax error|no tests to run|no test files|signal:|killed|"
    r"Error Trace:|Error:|panic_recovered|--- SKIP:", re.IGNORECASE
)


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def verify(mode, evidence):
    require(mode in {"red", "green"}, "mode must be red or green")
    exit_text = (evidence / f"{mode}.exit").read_text().strip()
    wanted_exit = "1" if mode == "red" else "0"
    require(exit_text == wanted_exit, f"{mode} requires Go exit {wanted_exit}, got {exit_text!r}")
    stderr = (evidence / f"{mode}.stderr").read_text()
    rows = []
    for number, line in enumerate((evidence / f"{mode}.jsonl").read_text().splitlines(), 1):
        require(bool(line.strip()), f"empty JSONL row {number}")
        row = json.loads(line)
        require(isinstance(row, dict), f"non-object Go event on row {number}")
        rows.append(row)
    require(bool(rows), "no Go test execution")
    fragments = defaultdict(str)
    counts = Counter()
    terminal = "fail" if mode == "red" else "pass"
    for row in rows:
        require(row.get("Package") == PACKAGE, "unexpected package/compiler event")
        name, action = row.get("Test"), row.get("Action")
        require(name is None or name in TESTS, f"unexpected test: {name}")
        allowed = {"start", "output", "pass", "fail"} if name is None else {"run", "output", "pass", "fail"}
        require(action in allowed, f"skipped/build-failed/unexpected action: {action}")
        if action == "output":
            require(isinstance(row.get("Output"), str), "missing output string")
        else:
            require("Output" not in row, "non-output event carries output")
        start = "start" if name is None else "run"
        if action in {"pass", "fail"}:
            require(counts[(name, start)] == 1, f"terminal before RUN/start: {name}")
        counts[(name, action)] += 1
        fragments[name] += row.get("Output", "")
    output = "".join(fragments.values())
    require(not FORBIDDEN.search(output + stderr), "runtime/setup/compile/assertion failure cannot count as threshold evidence")
    for name in TESTS | {None}:
        start = "start" if name is None else "run"
        require(counts[(name, start)] == 1, f"missing/duplicate {start}: {name}")
        require(counts[(name, terminal)] == 1, f"missing/duplicate {terminal}: {name}")
        other = "pass" if terminal == "fail" else "fail"
        require(counts[(name, other)] == 0, f"unexpected terminal: {name}")
    status, unit, balance, event = ("unknown", "USD", "nil", "false") if mode == "red" else ("ok", "CNY", "0", "true")
    for platform in ("deepseek", "kimi"):
        name = f"{TEST}/{platform}"
        observation = f"ISSUE1093_THRESHOLD_OBSERVATION platform={platform} status={status} unit={unit} balance={balance} event={event} calls=1"
        fragment = fragments[name]
        require(fragment.count("ISSUE1093_THRESHOLD_OBSERVATION") == 1, f"missing/duplicate observation: {name}")
        require(any(line.endswith(observation) for line in fragment.splitlines()), f"wrong business observation: {name}")
        require(fragment.count(MARKER) == (1 if mode == "red" else 0), f"wrong business assertion: {name}")
    require(output.count(MARKER) == (2 if mode == "red" else 0), "unexpected failure marker outside leaves")
    return {"result": "PASS", "mode": mode, "go_exit": int(exit_text), "package": PACKAGE, "tests": sorted(TESTS), "terminal": terminal}


def main():
    require(len(sys.argv) == 3, "usage: issue1093-threshold-oracle.py red|green EVIDENCE_DIR")
    mode, evidence = sys.argv[1], Path(sys.argv[2])
    require(mode in {"red", "green"}, "unknown mode")
    try:
        report = verify(mode, evidence)
    except Exception as error:
        (evidence / f"{mode}-oracle.json").write_text(json.dumps({"result": "FAIL", "mode": mode, "error": str(error)}, indent=2) + "\n")
        raise
    (evidence / f"{mode}-oracle.json").write_text(json.dumps(report, indent=2) + "\n")
    print(json.dumps(report, sort_keys=True))


if __name__ == "__main__":
    main()
