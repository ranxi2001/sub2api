"""Fixed, remote-only #1115/#1117 evidence; no inputs or production services.

The acceptance commit is the harness identity, never the candidate tested SHA.
RED adds only two byte-identical candidate functions to a complete baseline.
Compile/setup failures, skips and missing cases are errors, never behavioral RED.
"""

from collections import Counter, defaultdict
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import traceback


CANDIDATE = "200e549bebda1d6913bb471808e146312a205752"
BASELINE = "1ad3fe8dd964785d8c4f106163746d8e5acc057b"
REF = "refs/heads/acceptance/issue1115-redgreen-20261130"
PACKAGE = "github.com/Wei-Shaw/sub2api/internal/service"
ORACLE = "backend/internal/service/ratelimit_cn_frequency_429_test.go"
PRODUCTION = "backend/internal/service/ratelimit_cn_providers.go"
FIXTURE = "backend/internal/service/issue1115_same_oracle_test.go"
HANDLER = "TestHandleUpstreamError_CNFrequency429SnapshotExpiry"
ACCOUNT_HELPER = "newCNFrequency429SnapshotAccount"
PURE = "TestCNProviderQuotaSnapshotNearExhausted"
BOUNDARY = PURE + "_WindowResetBoundary"
UNKNOWN = PURE + "_ExpiredWindowUnknownUsage"
ASSERTION = "expired usage must not extend cooldown to another window"
CASES = (
    "expired_5h_with_weekly_headroom",
    "exact_5h_reset_with_weekly_headroom",
    "future_5h_guard_at_threshold",
    "expired_5h_with_weekly_guard",
    "expired_weekly_with_5h_headroom",
    "weekly_guard_keeps_earliest_future_reset",
    "missing_high_5h_reset_stays_conservative",
    "invalid_high_5h_reset_stays_conservative",
    "missing_high_weekly_reset_stays_conservative",
    "invalid_high_monthly_reset_stays_conservative",
    "expired_monthly_with_other_window_headroom",
    "expired_5h_and_weekly_with_valid_monthly_guard",
    "minimax_expired_5h",
    "deepseek_future_5h_guard",
    "opencode_keeps_its_quota_cooldown",
    "explicit_quota_still_cools_until_weekly_reset",
    "unknown_429_still_uses_quota_cooldown",
)
RED_CASES = {
    "expired_5h_with_weekly_headroom",
    "exact_5h_reset_with_weekly_headroom",
    "expired_weekly_with_5h_headroom",
    "expired_monthly_with_other_window_headroom",
    "minimax_expired_5h",
}


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2, ensure_ascii=False) + "\n")


def command(args, cwd, evidence):
    """No shell interpolation, command inputs, credentials or environment dumps."""
    result = subprocess.run(args, cwd=cwd, capture_output=True, check=False)
    with (evidence / "commands.log").open("a") as log:
        log.write(json.dumps({"cwd": str(cwd), "argv": args,
                              "exit_code": result.returncode}) + "\n")
    require(result.returncode == 0,
            f"command failed: {args!r}: {result.stderr.decode(errors='replace')}")
    return result.stdout


def git(root, evidence, *args):
    return command(["git", *args], root, evidence)


def extract_function(source, name):
    # These frozen, gofmt-formatted top-level functions end with an unindented
    # brace. Take the complete declaration through that brace, including LF;
    # never rewrite a body, helper call, assertion or table entry.
    pattern = rb"(?m)^func " + re.escape(name.encode()) + rb"\([^\n]*\n"
    starts = list(re.finditer(pattern, source))
    require(len(starts) == 1, f"missing/duplicate function: {name}")
    start = starts[0].start()
    end = re.search(rb"(?m)^}\n", source[starts[0].end():])
    require(end is not None, f"unterminated function: {name}")
    return source[start:starts[0].end() + end.end()]


def verify_tree(root, sha, evidence, fixture=None):
    require(git(root, evidence, "rev-parse", "HEAD").decode().strip() == sha,
            f"wrong checkout: {root}")
    # A full tracked diff check protects ALL baseline production and fixtures,
    # not just the originally defective blob. Ignored files are checked too.
    require(not git(root, evidence, "diff", "HEAD", "--"),
            f"tracked source changed in {root}")
    untracked = git(root, evidence, "ls-files", "--others", "-z").split(b"\0")
    actual = {item.decode() for item in untracked if item}
    expected = {FIXTURE} if fixture is not None else set()
    require(actual == expected, f"unexpected untracked files: {actual!r}")
    if fixture is not None:
        require((root / FIXTURE).read_bytes() == fixture, "RED fixture changed")
    blob = git(root, evidence, "rev-parse", f"{sha}:{PRODUCTION}").decode().strip()
    actual_blob = git(root, evidence, "hash-object", PRODUCTION).decode().strip()
    require(actual_blob == blob, "production blob differs from full source SHA")
    return {"tested_sha": sha,
            "tree": git(root, evidence, "rev-parse", "HEAD^{tree}").decode().strip(),
            "production_path": PRODUCTION, "production_blob": blob,
            "tracked_diff_empty": True, "untracked_files": sorted(actual)}


def expected_tests(side):
    names = {HANDLER} | {HANDLER + "/" + case for case in CASES}
    if side == "green":
        names |= {PURE, BOUNDARY, UNKNOWN}
        # Frozen candidate: Kimi has a monthly window; the other three do not.
        for provider in ("zhipu", "kimi", "minimax", "deepseek"):
            windows = ("5h", "weekly", "monthly") if provider == "kimi" else ("5h", "weekly")
            for window in windows:
                for reset in ("future", "expired", "exact_reset", "missing",
                              "invalid", "empty", "zero_timestamp"):
                    for used in (89, 90, 99):
                        names.add(f"{BOUNDARY}/{provider}/{window}/{reset}/{used}")
        for value in ("<nil>", "unknown", "NaN", "Inf", "-1", "true"):
            names.add(UNKNOWN + "/" + value)
    return names


def validate_events(side, folder, code):
    raw = (folder / "tests.jsonl").read_text()
    stderr = (folder / "stderr.log").read_text()
    rows = []
    for number, line in enumerate(raw.splitlines(), 1):
        require(line.strip(), f"empty JSON line {number}")
        row = json.loads(line)  # Non-JSON output is not silently ignored.
        require(isinstance(row, dict), f"invalid JSON event {number}")
        rows.append(row)
    require(rows, "missing Go JSON events")
    allowed_actions = {"start", "run", "pause", "cont", "pass", "fail", "output"}
    require(all(row.get("Action") in allowed_actions for row in rows),
            "unknown event action, skipped test or build failure")
    starts = [row for row in rows if row.get("Action") == "start"]
    require(len(starts) == 1 and not starts[0].get("Test"),
            "expected exactly one package start")
    output = "".join(row.get("Output", "") for row in rows) + stderr
    for forbidden in ("[build failed]", "no tests to run", "[no test files]",
                      "panic:", "fatal error:", "test timed out", "WARNING: DATA RACE"):
        require(forbidden not in output, f"invalid {side}: {forbidden}")
    require(not any(row.get("Action") in ("skip", "build-fail") for row in rows),
            "skipped test or build failure")
    require(all(row.get("Package") == PACKAGE for row in rows),
            "unexpected/missing event package")
    by_test = defaultdict(list)
    for row in rows:
        if row.get("Test"):
            by_test[row["Test"]].append(row)
    expected = expected_tests(side)
    # Record actual events BEFORE judging exact sets, so unexpected counts and
    # assertion failures remain available for parent review without adjustment.
    actual_summary = {
        "tested_sha": BASELINE if side == "red" else CANDIDATE,
        "exit_code": code,
        "top_level_tests": sorted(name for name in by_test if "/" not in name),
        "subtests": sorted(name for name in by_test if "/" in name),
        "run": [r["Test"] for r in rows if r.get("Action") == "run" and r.get("Test")],
        "pass": [r["Test"] for r in rows if r.get("Action") == "pass" and r.get("Test")],
        "fail": [r["Test"] for r in rows if r.get("Action") == "fail" and r.get("Test")],
    }
    write_json(folder / "observed.json", actual_summary)
    require(set(by_test) == expected,
            f"{side} unexpected/missing tests: extra={sorted(set(by_test)-expected)}, "
            f"missing={sorted(expected-set(by_test))}")
    failures = {HANDLER} | {HANDLER + "/" + case for case in RED_CASES} if side == "red" else set()
    require(code == (1 if side == "red" else 0), f"unexpected {side} exit code {code}")
    for name in sorted(expected):
        actions = Counter(row.get("Action") for row in by_test[name])
        want = "fail" if name in failures else "pass"
        require(actions["run"] == 1 and actions[want] == 1 and
                actions["pass"] + actions["fail"] + actions["skip"] == 1,
                f"{name}: expected one run and {want}, got {dict(actions)}")
        if name in failures and name != HANDLER:
            text = "".join(row.get("Output", "") for row in by_test[name])
            require(text.count(ASSERTION) == 1, f"wrong RED failure: {name}: {text}")
            require(text.count("Error Trace:") == 1 and text.count("Error:") == 1
                    and "Should be false" in text,
                    f"RED did not fail solely at the expected assertion: {name}")
    require(output.count("Error Trace:") == (5 if side == "red" else 0),
            "unexpected assertion output outside the five RED counterexamples")
    package_ends = [row["Action"] for row in rows
                    if not row.get("Test") and row.get("Action") in ("pass", "fail")]
    require(package_ends == (["fail"] if side == "red" else ["pass"]),
            f"invalid package outcome: {package_ends}")
    return {"status": "accepted", "tested_sha": actual_summary["tested_sha"],
            "top_level_count": len(actual_summary["top_level_tests"]),
            "subtest_count": len(actual_summary["subtests"]),
            "handler_subtest_count": len(CASES),
            "handler_pass_count": 12 if side == "red" else 17,
            "handler_fail_count": 5 if side == "red" else 0,
            "helper_boundary_leaf_count": 189 if side == "green" else 0,
            "helper_unknown_usage_leaf_count": 6 if side == "green" else 0}


def run_tests(side, root, evidence):
    folder = evidence / side
    folder.mkdir()
    tops = [HANDLER] if side == "red" else [HANDLER, PURE, BOUNDARY, UNKNOWN]
    args = ["go", "test", "-tags=unit", "./internal/service", "-run",
            "^(" + "|".join(tops) + ")$", "-count=1", "-json", "-timeout=8m"]
    write_json(folder / "command.json", {"argv": args, "cwd": str(root / "backend"),
                                        "GOMAXPROCS": "2", "GOFLAGS": "-p=2"})
    with (folder / "tests.jsonl").open("wb") as stdout, (folder / "stderr.log").open("wb") as stderr:
        try:
            result = subprocess.run(args, cwd=root / "backend", stdout=stdout,
                                    stderr=stderr, timeout=18 * 60, check=False)
            code = result.returncode
        except subprocess.TimeoutExpired:
            (folder / "exitcode.txt").write_text("timeout\n")
            raise RuntimeError(f"{side} command timeout; not behavioral RED") from None
    (folder / "exitcode.txt").write_text(str(code) + "\n")
    return validate_events(side, folder, code)


def main():
    require(os.environ.get("GITHUB_ACTIONS") == "true" and
            os.environ.get("GITHUB_EVENT_NAME") == "push" and
            os.environ.get("GITHUB_REF") == REF, "remote fixed-branch push only")
    workspace = Path(os.environ["GITHUB_WORKSPACE"])
    temporary = Path(os.environ["RUNNER_TEMP"])
    evidence = temporary / "issue1115-redgreen"
    evidence.mkdir(exist_ok=True)
    manifest = {"status": "running", "harness_sha": os.environ["GITHUB_SHA"],
                "candidate_tested_sha": CANDIDATE, "baseline_tested_sha": BASELINE,
                "candidate_check": False,
                "scope": "unit fakes only; acceptance-branch external evidence",
                "started_utc": datetime.now(timezone.utc).isoformat(), "results": {}}
    write_json(evidence / "manifest.json", manifest)
    try:
        os.environ["GOMAXPROCS"] = "2"
        os.environ["GOFLAGS"] = "-p=2"
        harness, source = workspace / "harness", workspace / "candidate"
        require(git(harness, evidence, "rev-parse", "HEAD").decode().strip()
                == manifest["harness_sha"], "wrong harness checkout")
        require(not git(harness, evidence, "status", "--porcelain"), "dirty harness")
        for relative in (".github/scripts/issue1115-redgreen.py",
                         ".github/workflows/issue1115-redgreen.yml"):
            manifest.setdefault("harness_file_sha256", {})[relative] = sha256((harness / relative).read_bytes())
        manifest["candidate_checkout"] = verify_tree(source, CANDIDATE, evidence)
        require(git(source, evidence, "rev-parse", "HEAD^").decode().strip() == BASELINE,
                "candidate no longer has the frozen baseline parent")
        (evidence / "go-version.txt").write_bytes(command(["go", "version"], source, evidence))
        candidate = (source / ORACLE).read_bytes()
        functions = {name: extract_function(candidate, name) for name in (ACCOUNT_HELPER, HANDLER)}
        fixture = (b'//go:build unit\n\npackage service\n\nimport (\n'
                   b'\t"testing"\n\t"time"\n\n'
                   b'\t"github.com/Wei-Shaw/sub2api/internal/config"\n'
                   b'\t"github.com/stretchr/testify/require"\n)\n\n'
                   + b"\n".join(functions.values()))
        hashes = {}
        for name, original in functions.items():
            copied = extract_function(fixture, name)
            require(copied == original, f"fixture function changed: {name}")
            hashes[name] = {"candidate_sha256": sha256(original),
                            "fixture_sha256": sha256(copied), "bytes": len(original)}
        manifest["same_oracle_functions"] = hashes
        manifest["fixture_sha256"] = sha256(fixture)
        (evidence / "same-oracle-fixture.go.txt").write_bytes(fixture)
        (evidence / "candidate-frequency-test.go.txt").write_bytes(candidate)
        red, green = temporary / "issue1115-red", temporary / "issue1115-green"
        for root, sha in ((red, BASELINE), (green, CANDIDATE)):
            require(not root.exists(), f"worktree already exists: {root}")
            git(source, evidence, "worktree", "add", "--detach", str(root), sha)
            verify_tree(root, sha, evidence)
        require(not (red / FIXTURE).exists(), "baseline fixture collision")
        (red / FIXTURE).write_bytes(fixture)
        manifest["red_source"] = verify_tree(red, BASELINE, evidence, fixture)
        manifest["green_source"] = verify_tree(green, CANDIDATE, evidence)
        require((green / ORACLE).read_bytes() == candidate, "GREEN oracle changed")
        write_json(evidence / "manifest.json", manifest)
        # Sequential, independent worktrees. Any RED mismatch stops here and
        # preserves the original events; never broaden the expected failure set.
        for side, root, sha, overlay in (("red", red, BASELINE, fixture),
                                         ("green", green, CANDIDATE, None)):
            verify_tree(root, sha, evidence, overlay)
            result = run_tests(side, root, evidence)
            verify_tree(root, sha, evidence, overlay)
            manifest["results"][side] = result
            write_json(evidence / "manifest.json", manifest)
        manifest["status"] = "accepted"
        print(json.dumps(manifest["results"], indent=2))
    except Exception as error:
        manifest["status"] = "failed"
        manifest["error"] = str(error)
        (evidence / "runner-error.log").write_text(traceback.format_exc())
        print(f"Evidence rejected: {error}", file=sys.stderr)
    finally:
        manifest["finished_utc"] = datetime.now(timezone.utc).isoformat()
        write_json(evidence / "manifest.json", manifest)
    return 0 if manifest["status"] == "accepted" else 1


if __name__ == "__main__":
    sys.exit(main())
