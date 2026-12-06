#!/usr/bin/env python3
"""CI-only historical threshold evidence; never overlay delivery production code."""

import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys


BASELINE = "d77c6b5f9ed52cbf5da9521bdaddbe98f2e5490a"
CANDIDATE_BASE = "33ccaf48cba0105de45db42999ed644d2959bd01"
DEFECT = "backend/internal/service/account_ops_balance.go"
BASELINE_DEFECT_BLOB = "7f0b24fc6cca933791431748164ec6a2dc2fa533"
FIXTURE = "backend/internal/repository/issue1093_threshold_oracle_integration_test.go"
FIXTURE_SHA256 = "7e1a74847b60a39ca238ffc0c7611becc065b468900ce8fc4ca7dbcf9505c1b9"
ORACLE = ".github/scripts/issue1093-threshold-oracle.py"
ORACLE_SHA256 = "3f034f7bc1bbcc63fe414419fa7752ab8fbf7180cef25eb433baaf2679bdaa13"
TEST = "TestIssue1093CNThresholdHistoricalOracle"


def git(root, *args):
    return subprocess.check_output(["git", "-C", str(root), *args], text=True).strip()


def digest(path):
    return hashlib.sha256(path.read_bytes()).hexdigest()


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def clean(root):
    return git(root, "status", "--porcelain=v1", "--untracked-files=all")


def main():
    require(os.environ.get("CI") == "true" and os.environ.get("GITHUB_ACTIONS") == "true", "remote GitHub CI only")
    root = Path(git(Path.cwd(), "rev-parse", "--show-toplevel"))
    temp = Path(os.environ["RUNNER_TEMP"]).resolve()
    evidence = Path(os.environ["EVIDENCE_DIR"]).resolve()
    require(evidence.is_relative_to(temp) and not evidence.is_relative_to(root), "evidence must stay outside the checkout in RUNNER_TEMP")
    require(not evidence.exists(), "refuse to reuse evidence from an earlier execution")
    evidence.mkdir(parents=True)
    require(clean(root) == "", "candidate checkout must start clean")
    candidate = git(root, "rev-parse", "HEAD")
    require(candidate == os.environ["EXPECTED_CANDIDATE"], "checkout is not the exact event head")
    subprocess.run(["git", "-C", str(root), "merge-base", "--is-ancestor", CANDIDATE_BASE, candidate], check=True)
    require(git(root, "diff", "--name-only", CANDIDATE_BASE, candidate, "--", "backend").splitlines() == [FIXTURE], "frozen candidate backend may only add the oracle fixture")
    require(git(root, "rev-parse", f"{BASELINE}:{DEFECT}") == BASELINE_DEFECT_BLOB, "historical defect source identity changed")
    require(digest(root / FIXTURE) == FIXTURE_SHA256, "fixture differs from reviewed oracle")
    require(digest(root / ORACLE) == ORACLE_SHA256, "assessor differs from reviewed oracle")
    require(os.environ.get("SUB2API_TEST_POSTGRES_DSN") == "postgres://fixture:fixture@127.0.0.1:15432/sub2api_test?sslmode=disable&TimeZone=UTC", "only isolated CI PostgreSQL is allowed")
    require(os.environ.get("SUB2API_TEST_REDIS_URL") == "redis://127.0.0.1:16379/0", "only isolated CI Redis is allowed")

    command = ["go", "test", "-json", "-tags=integration", "./internal/repository", "-run", f"^{TEST}$", "-count=1", "-timeout=10m"]
    identities = {
        "baseline": BASELINE, "candidate": candidate, "candidate_base": CANDIDATE_BASE,
        "baseline_backend_tree": git(root, "rev-parse", f"{BASELINE}:backend"),
        "candidate_backend_tree": git(root, "rev-parse", f"{candidate}:backend"),
        "baseline_defect_blob": BASELINE_DEFECT_BLOB,
        "candidate_defect_blob": git(root, "rev-parse", f"{candidate}:{DEFECT}"),
        "fixture_path": FIXTURE, "fixture_sha256": FIXTURE_SHA256,
        "fixture_blob": git(root, "rev-parse", f"{candidate}:{FIXTURE}"),
        "oracle_sha256": ORACLE_SHA256, "oracle_blob": git(root, "rev-parse", f"{candidate}:{ORACLE}"),
        "runner_blob": git(root, "rev-parse", f"{candidate}:.github/scripts/issue1093-threshold-evidence.py"),
        "command": command, "baseline_overlay": [FIXTURE], "production_shims": [],
        "github_run_id": os.environ["GITHUB_RUN_ID"], "github_run_attempt": os.environ["GITHUB_RUN_ATTEMPT"],
    }
    (evidence / "identity.json").write_text(json.dumps(identities, indent=2) + "\n")
    for path in (FIXTURE, ORACLE, ".github/scripts/issue1093-threshold-evidence.py", ".github/workflows/issue1093-threshold-evidence.yml"):
        shutil.copyfile(root / path, evidence / Path(path).name)
    (evidence / "toolchain.txt").write_text(subprocess.check_output(["go", "version"], text=True))
    gates = []
    for mode, revision in (("red", BASELINE), ("green", candidate)):
        workspace = temp / f"issue1093-threshold-{mode}"
        require(not workspace.exists(), "refuse to reuse a historical/candidate workspace")
        subprocess.run(["git", "-C", str(root), "worktree", "add", "--detach", str(workspace), revision], check=True)
        require(clean(workspace) == "", f"{mode} workspace must start clean")
        if mode == "red":
            require(not (workspace / FIXTURE).exists(), "baseline already contains the new fixture")
            shutil.copyfile(root / FIXTURE, workspace / FIXTURE)
        expected_status = f"?? {FIXTURE}" if mode == "red" else ""

        def guard():
            require(git(workspace, "rev-parse", "HEAD") == revision, "workspace revision changed")
            require(clean(workspace) == expected_status, f"{mode} source changed outside the sole fixture overlay")
            require(digest(workspace / FIXTURE) == FIXTURE_SHA256, "RED and GREEN must use byte-identical assertions")
            require(clean(root) == "", "delivery checkout changed")

        guard()
        with (evidence / f"{mode}.jsonl").open("w") as stdout, (evidence / f"{mode}.stderr").open("w") as stderr:
            result = subprocess.run(command, cwd=workspace / "backend", stdout=stdout, stderr=stderr, check=False)
        (evidence / f"{mode}.exit").write_text(str(result.returncode) + "\n")
        guard()
        (evidence / f"{mode}-source-status.json").write_text(json.dumps({"head": revision, "status": clean(workspace), "fixture_sha256": digest(workspace / FIXTURE), "guard": "passed"}, indent=2) + "\n")
        with (evidence / f"{mode}-oracle.log").open("w") as output:
            gate = subprocess.run([sys.executable, str(root / ORACLE), mode, str(evidence)], stdout=output, stderr=subprocess.STDOUT, check=False)
        gates.append(gate.returncode)
    require(gates == [0, 0], "historical RED/candidate GREEN oracle rejected evidence; inspect uploaded raw logs")
    (evidence / "pair.json").write_text(json.dumps({"result": "PASS", "baseline": BASELINE, "candidate": candidate, "same_fixture_sha256": FIXTURE_SHA256, "oracle_sha256": ORACLE_SHA256}) + "\n")
    print("Historical RED and candidate GREEN accepted; raw evidence is in RUNNER_TEMP.")


if __name__ == "__main__":
    main()
