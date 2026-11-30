"""Remote-only external #1118 acceptance, using frozen candidate tests verbatim.

RED overlays exactly three complete baseline production blobs on a candidate
worktree. GREEN uses a separate clean candidate worktree. Only the expected
behavioral assertions count as RED; raw evidence is written before judging it.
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


CANDIDATE = "7c26128fe383744673bca02ce2bd6f0ef8aaa6e0"
BASELINE = "b4f50b6e79286318a18fdb753e5ea6d4b6719560"
REF = "refs/heads/acceptance/issue1118-stream-delivery-20261130"
PACKAGE = "github.com/Wei-Shaw/sub2api/internal/service"
PREFIX = "TestAnthropicToolMarkupGuard"
SERVICE = "backend/internal/service/"
PRODUCTION = tuple(SERVICE + name for name in (
    "gateway_tool_markup_guard.go", "gateway_upstream_response.go",
    "openai_gateway_messages_anthropic_native.go",
))
FIXTURES = tuple(SERVICE + name for name in (
    "gateway_tool_markup_guard_test.go", "gateway_tool_markup_guard_delivery_test.go",
))
HARNESS_FILES = (".github/scripts/issue1118-stream-delivery.py",
                 ".github/workflows/issue1118-stream-delivery.yml")
COUNTEREXAMPLES = (
    ("F1", PREFIX + "KeepaliveAndCancellationWhileHeld/native/rejected/finish", 286),
    ("F2", PREFIX + "TerminalDeliveryFailure/native/write", 185),
    ("F3", PREFIX + "EventNames/native/message/markup", 388),
)


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def sha256(data):
    return hashlib.sha256(data).hexdigest()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2, ensure_ascii=False) + "\n")


def command(args, root, evidence):
    result = subprocess.run(args, cwd=root, capture_output=True, check=False)
    with (evidence / "commands.jsonl").open("a") as log:
        log.write(json.dumps({"argv": args, "cwd": str(root),
                              "exit_code": result.returncode}) + "\n")
    require(result.returncode == 0,
            f"command failed: {args!r}: {result.stderr.decode(errors='replace')}")
    return result.stdout


def git(root, evidence, *args):
    return command(["git", *args], root, evidence)


def verify_tree(root, evidence, blobs, fixtures, red=False):
    require(git(root, evidence, "rev-parse", "HEAD").decode().strip() == CANDIDATE,
            f"wrong candidate HEAD: {root}")
    changed = {p.decode() for p in git(root, evidence, "diff", "--name-only", "-z",
                                     "HEAD", "--").split(b"\0") if p}
    require(changed == (set(PRODUCTION) if red else set()),
            f"unexpected changed paths: {root}: {sorted(changed)}")
    # Include ignored files: no generated fixture, module edit or extra source.
    require(not git(root, evidence, "ls-files", "--others", "-z"),
            f"unexpected untracked files: {root}")
    production = {}
    for path in PRODUCTION:
        actual = git(root, evidence, "hash-object", "--no-filters", path).decode().strip()
        expected = blobs[path]["baseline_blob" if red else "candidate_blob"]
        require(actual == expected, f"production blob mismatch: {root}: {path}")
        production[path] = actual
    fixture_hashes = {path: sha256((root / path).read_bytes()) for path in FIXTURES}
    require(fixture_hashes == fixtures, f"candidate test bytes changed: {root}")
    return {"head_sha": CANDIDATE, "production_blobs": production,
            "fixture_sha256": fixture_hashes, "changed_paths": sorted(changed),
            "other_tracked_paths_unchanged": True, "untracked_files": []}


def validate_events(folder, code, tops, counterexample=None):
    raw = (folder / "stdout.jsonl").read_text()
    stderr = (folder / "stderr.log").read_text()
    rows = []
    for number, line in enumerate(raw.splitlines(), 1):
        require(line.strip(), f"empty JSON line {number}")
        row = json.loads(line)
        require(isinstance(row, dict), f"invalid JSON event {number}")
        rows.append(row)
    require(rows, "missing Go JSON events")
    by_test = defaultdict(list)
    for row in rows:
        if row.get("Test"):
            by_test[row["Test"]].append(row)
    actual_tops = sorted(name for name in by_test if "/" not in name)
    subs = sorted(name for name in by_test if "/" in name)
    leaves = sorted(name for name in by_test
                    if not any(other.startswith(name + "/") for other in by_test))
    observed = {
        "exit_code": code, "top_level_tests": actual_tops, "subtests": subs,
        "top_level_count": len(actual_tops), "subtest_count": len(subs),
        "leaf_tests": leaves,
        "actions": {name: dict(Counter(row.get("Action") for row in events))
                    for name, events in sorted(by_test.items())},
    }
    write_json(folder / "observed.json", observed)
    require(all(row.get("Package") == PACKAGE for row in rows),
            "unexpected/missing event package")
    require(all(row.get("Action") in {"start", "run", "pause", "cont", "output",
                                        "pass", "fail"} for row in rows),
            "unknown event action, skip or build failure")
    starts = [row for row in rows if row.get("Action") == "start"]
    require(len(starts) == 1 and not starts[0].get("Test"),
            "expected exactly one package start")
    output = "".join(row.get("Output", "") for row in rows) + stderr
    for forbidden in ("[build failed]", "no tests to run", "[no test files]",
                      "panic:", "fatal error:", "test timed out", "DATA RACE",
                      "race detected during execution of test"):
        require(forbidden not in output, f"invalid evidence: {forbidden}")
    red = counterexample is not None
    want = "fail" if red else "pass"
    require(code == (1 if red else 0), f"unexpected exit code: {code}")
    require(set(actual_tops) == tops, f"unexpected/missing top-level tests: {actual_tops}")
    if red:
        label, leaf, line = counterexample
        # The frozen tests use t.Run with slash-joined names, which does not
        # register synthetic parent tests. Check every actual ancestor instead.
        require(leaves == [leaf], f"{label}: expected exactly one leaf: {leaves}")
        require(all(name == leaf or leaf.startswith(name + "/") for name in by_test),
                f"{label}: unexpected test outside selected ancestry")
    else:
        require(all(name.split("/", 1)[0] in tops for name in by_test),
                "GREEN ran an unselected test")
    for name, events in by_test.items():
        actions = Counter(row.get("Action") for row in events)
        require(actions["run"] == 1 and actions[want] == 1 and
                actions["pass"] + actions["fail"] == 1,
                f"{name}: expected one run and {want}: {dict(actions)}")
    ends = [row["Action"] for row in rows
            if not row.get("Test") and row.get("Action") in ("pass", "fail")]
    require(ends == [want], f"unexpected package outcome: {ends}")
    require(output.count("Error Trace:") == (1 if red else 0) and
            output.count("Error:") == (1 if red else 0),
            "unexpected number of assertion failures")
    if red:
        assertion = "".join(row.get("Output", "") for row in by_test[leaf])
        require(assertion.count("Error Trace:") == 1 and assertion.count("Error:") == 1
                and f"gateway_tool_markup_guard_delivery_test.go:{line}" in assertion,
                f"{label}: failure is not at the frozen behavior assertion")
        if label == "F1":
            require("Received unexpected error:" in assertion and
                    "context deadline exceeded" in assertion and
                    assertion.count("held content must not disable neutral keepalive") == 1,
                    "F1: missing held-content neutral-keepalive assertion")
        elif label == "F2":
            require("Target error should be in err chain:" in assertion and
                    re.search(r'expected:\s*"io: read/write on closed pipe"', assertion),
                    "F2: missing io.ErrClosedPipe ErrorIs assertion")
        else:
            require('Expected error with "anthropic tool-call markup was returned as '
                    'plain text" in chain but got nil.' in assertion,
                    "F3: missing markup ErrorIs assertion")
    return {"status": "accepted", **observed}


def run_tests(root, evidence, tops, counterexample=None):
    label = counterexample[0] if counterexample else "green-race"
    folder = evidence / label
    folder.mkdir()
    # Go splits -run at slashes: anchor EACH segment, not just the full string.
    selection = ("/".join("^" + re.escape(part) + "$"
                          for part in counterexample[1].split("/"))
                 if counterexample else "^" + PREFIX)
    args = ["go", "test"] + ([] if counterexample else ["-race"])
    args += ["-tags=unit", "./internal/service", "-run", selection,
             "-count=1", "-json", "-timeout=10m"]
    write_json(folder / "command.json", {"argv": args, "cwd": str(root / "backend"),
                                        "GOMAXPROCS": "2", "GOFLAGS": "-p=2"})
    with (folder / "stdout.jsonl").open("wb") as stdout, (folder / "stderr.log").open("wb") as stderr:
        try:
            result = subprocess.run(args, cwd=root / "backend", stdout=stdout,
                                    stderr=stderr, timeout=18 * 60, check=False)
        except subprocess.TimeoutExpired:
            write_json(folder / "exit.json", {"exit_code": None, "harness_timeout": True})
            raise RuntimeError(f"{label}: command timeout, not behavioral RED") from None
    # Preserve the real process code BEFORE parsing or judging any output.
    write_json(folder / "exit.json", {"exit_code": result.returncode, "harness_timeout": False})
    return validate_events(folder, result.returncode, tops, counterexample)


def main():
    require(os.environ.get("GITHUB_ACTIONS") == "true" and
            os.environ.get("GITHUB_EVENT_NAME") == "push" and
            os.environ.get("GITHUB_REF") == REF, "remote fixed-branch push only")
    workspace = Path(os.environ["GITHUB_WORKSPACE"])
    temporary = Path(os.environ["RUNNER_TEMP"])
    evidence = temporary / "issue1118-acceptance"
    evidence.mkdir(exist_ok=True)
    manifest = {
        "status": "running", "harness_sha": os.environ["GITHUB_SHA"],
        "candidate_tested_sha": CANDIDATE, "baseline_production_sha": BASELINE,
        "candidate_check": False, "scope": "external acceptance; synthetic unit fakes only",
        "started_utc": datetime.now(timezone.utc).isoformat(), "results": {},
    }
    write_json(evidence / "manifest.json", manifest)
    try:
        os.environ["GOMAXPROCS"] = "2"
        os.environ["GOFLAGS"] = "-p=2"
        harness, source = workspace / "harness", workspace / "candidate"
        require(git(harness, evidence, "rev-parse", "HEAD").decode().strip()
                == manifest["harness_sha"], "wrong harness checkout")
        require(not git(harness, evidence, "status", "--porcelain"), "dirty harness")
        manifest["harness_file_sha256"] = {
            path: sha256((harness / path).read_bytes()) for path in HARNESS_FILES}
        blobs = {}
        for path in PRODUCTION:
            blobs[path] = {
                key: git(source, evidence, "rev-parse", f"{sha}:{path}").decode().strip()
                for key, sha in (("candidate_blob", CANDIDATE), ("baseline_blob", BASELINE))}
        manifest["production_blobs"] = blobs
        fixtures, tops = {}, set()
        for path in FIXTURES:
            data = git(source, evidence, "show", f"{CANDIDATE}:{path}")
            fixtures[path] = sha256(data)
            names = re.findall(rb"(?m)^func (TestAnthropicToolMarkupGuard\w*)\(", data)
            require(names and not tops.intersection(name.decode() for name in names),
                    f"missing/duplicate top-level fixture names: {path}")
            tops.update(name.decode() for name in names)
            (evidence / (Path(path).name + ".txt")).write_bytes(data)
        require(len(tops) == 10, "frozen selection must contain all 10 top-level tests")
        manifest["fixture_sha256"] = fixtures
        manifest["green_expected_top_level_tests"] = sorted(tops)
        manifest["candidate_checkout"] = verify_tree(source, evidence, blobs, fixtures)
        (evidence / "go-version.txt").write_bytes(command(["go", "version"], source, evidence))
        red, green = temporary / "issue1118-red", temporary / "issue1118-green"
        for root in (red, green):
            require(not root.exists(), f"worktree already exists: {root}")
            git(source, evidence, "worktree", "add", "--detach", str(root), CANDIDATE)
            verify_tree(root, evidence, blobs, fixtures)
        for path in PRODUCTION:
            (red / path).write_bytes(git(source, evidence, "show", f"{BASELINE}:{path}"))
        manifest["red_source"] = verify_tree(red, evidence, blobs, fixtures, red=True)
        manifest["green_source"] = verify_tree(green, evidence, blobs, fixtures)
        write_json(evidence / "manifest.json", manifest)
        # Fail closed at the first unexpected result; do not relax assertions,
        # retry without -race, modify tests or classify setup failure as RED.
        for case in COUNTEREXAMPLES:
            manifest["current_gate"] = case[0]
            write_json(evidence / "manifest.json", manifest)
            verify_tree(red, evidence, blobs, fixtures, red=True)
            result = run_tests(red, evidence, {case[1].split("/", 1)[0]}, case)
            verify_tree(red, evidence, blobs, fixtures, red=True)
            manifest["results"][case[0]] = result
            write_json(evidence / "manifest.json", manifest)
        manifest["current_gate"] = "green-race"
        write_json(evidence / "manifest.json", manifest)
        verify_tree(green, evidence, blobs, fixtures)
        result = run_tests(green, evidence, tops)
        verify_tree(green, evidence, blobs, fixtures)
        manifest["results"]["green-race"] = result
        manifest["status"] = "accepted"
        manifest["current_gate"] = "complete"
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
