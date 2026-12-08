"""Run the identical PostgreSQL oracle on historical RED or clean candidate GREEN.

Only CI invokes this runner. The candidate checkout is never rewritten; RED is
the full historical commit plus two integration-only oracle files.
"""

import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys


BASELINE = "739d9f24bc215524a735310860b5fa86a081ea64"
ORACLES = (
    "backend/internal/repository/oauth_pool_evidence_recovery_integration_test.go",
    "backend/internal/service/oauth_pool_integration_helper.go",
)
PRODUCTION = (
    "backend/internal/service/oauth_pool_policy.go",
    "backend/internal/accounttimer/oauth_disposition.go",
    "backend/internal/repository/oauth_pool_policy.go",
)
R1 = "TestOAuthPoolEvidenceFieldVersionsPostgres"
R2 = "TestOAuthPoolRecoveryRevalidatesStableEvidencePostgres"
R1_RED = (
    "stale_5h_partial_7d", "missing_version", "invalid_version",
    "relative_reset_elapsed", "relative_reset_missing_version",
)
R1_GREEN = ("fresh_5h", "legacy_unversioned", "relative_reset_future")
R2_CASES = tuple(
    f"{action}/{interruption}"
    for action in ("disable", "pause")
    for interruption in ("hysteresis", "unknown_then_hysteresis")
)


def git(*args, cwd=None):
    return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()


def main():
    phase = sys.argv[1]
    if phase not in ("red", "green"):
        raise ValueError("expected red or green")
    candidate = os.environ["EXPECTED_HEAD_SHA"]
    if git("rev-parse", "HEAD") != candidate or git("status", "--porcelain"):
        raise RuntimeError("runner requires the exact clean candidate checkout")
    evidence = Path(os.environ["EVIDENCE_DIR"])
    evidence.mkdir(parents=True, exist_ok=True)
    worktree = Path(os.environ["RUNNER_TEMP"]) / f"oauth-pool-{phase}-source"
    source = BASELINE if phase == "red" else candidate
    subprocess.run(["git", "worktree", "add", "--detach", str(worktree), source], check=True)
    hashes = {}
    for path in ORACLES:
        content = subprocess.check_output(["git", "show", f"{candidate}:{path}"])
        if phase == "red":
            target = worktree / path
            if target.exists():
                raise RuntimeError(f"historical oracle path already exists: {path}")
            target.write_bytes(content)
        if (worktree / path).read_bytes() != content:
            raise RuntimeError(f"oracle differs: {path}")
        hashes[path] = hashlib.sha256(content).hexdigest()

    def identity():
        production = {}
        for path in PRODUCTION:
            expected = git("rev-parse", f"{source}:{path}")
            actual = git("hash-object", path, cwd=worktree)
            if expected != actual:
                raise RuntimeError(f"production blob changed: {path}")
            production[path] = actual
        if git("diff", "--name-only", cwd=worktree):
            raise RuntimeError("tested tree has tracked modifications")
        untracked = git("ls-files", "--others", "--exclude-standard", cwd=worktree).splitlines()
        if sorted(untracked) != (sorted(ORACLES) if phase == "red" else []):
            raise RuntimeError(f"unexpected untracked files: {untracked}")
        for path in ORACLES:
            if hashlib.sha256((worktree / path).read_bytes()).hexdigest() != hashes[path]:
                raise RuntimeError(f"oracle changed during execution: {path}")
        return {"head": git("rev-parse", "HEAD", cwd=worktree), "production": production}

    command = [
        "go", "test", "-json", "-tags=integration", "./internal/repository",
        "-run", f"^({R1}|{R2})$", "-count=1", "-timeout=10m",
    ]
    manifest = {"phase": phase, "candidate": candidate, "baseline": BASELINE,
                "source": source, "oracle_sha256": hashes, "command": command,
                "before": identity()}
    (evidence / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    with (evidence / "stdout.jsonl").open("w") as stdout, (evidence / "stderr.log").open("w") as stderr:
        result = subprocess.run(command, cwd=worktree / "backend", stdout=stdout, stderr=stderr)
    (evidence / "exit.txt").write_text(f"{result.returncode}\n")
    manifest["after"] = identity()
    (evidence / "manifest.json").write_text(json.dumps(manifest, indent=2) + "\n")
    statuses, outputs, ran = {}, {}, set()
    for line in (evidence / "stdout.jsonl").read_text().splitlines():
        event = json.loads(line)
        action, test = event["Action"], event.get("Test", "")
        if action == "run":
            ran.add(test)
        if action in ("pass", "fail", "skip"):
            statuses[test] = action
        outputs[test] = outputs.get(test, "") + event.get("Output", "")
        if action in ("build-fail", "build-output") and "[build failed]" in event.get("Output", ""):
            raise RuntimeError("compilation failure is not behavioral RED")
    expected = {f"{R1}/{case}": "pass" for case in R1_GREEN}
    expected.update({f"{R1}/{case}": "fail" if phase == "red" else "pass" for case in R1_RED})
    expected.update({f"{R2}/{case}": "fail" if phase == "red" else "pass" for case in R2_CASES})
    verdict = {"expected": expected, "observed": statuses, "exit": result.returncode}
    (evidence / "oracle.json").write_text(json.dumps(verdict, indent=2) + "\n")
    for test, status in expected.items():
        if test not in ran or statuses.get(test) != status:
            raise RuntimeError(f"missing behavioral result {test}: expected {status}")
        if status == "fail":
            marker = ("R1: retained 5h evidence must not authorize exhaustion" if test.startswith(R1)
                      else "R2: hysteresis must revoke the queued close permission")
            if marker not in outputs.get(test, ""):
                raise RuntimeError(f"unexpected RED failure: {test}")
    allowed_failures = {test for test, status in expected.items() if status == "fail"}
    allowed_failures.update(("", R1, R2, f"{R2}/disable", f"{R2}/pause") if phase == "red" else ())
    if any(status == "skip" or status == "fail" and test not in allowed_failures for test, status in statuses.items()):
        raise RuntimeError("unexpected failure or skipped integration coverage")
    package_result = "fail" if phase == "red" else "pass"
    if statuses.get("") != package_result or result.returncode != (1 if phase == "red" else 0):
        raise RuntimeError("package/exit result does not match the behavioral oracle")
    print(json.dumps({"phase": phase, "source": source, "oracle": "accepted", "leaves": len(expected)}))


if __name__ == "__main__":
    main()
