"""Run isolated historical RED or exact-candidate GREEN; used only by remote CI."""
import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import traceback

from pr1220_evidence import SUITES, validate

ROOT = Path(__file__).resolve().parents[2]
R2_BASE = "2d685bf1743e59c2c856faad3ba820dad6cf400a"
R3_BASE = "5b539045377dfa19aee08781e737afee42ab4b60"
R2_SOURCE = ["backend/internal/repository/user_rpm_cache.go"]
R3_SOURCE = ["backend/internal/service/" + name for name in (
    "gateway_anthropic_passthrough.go", "gateway_upstream_response.go",
    "gemini_image_output_accounting.go", "grok_search_count.go", "image_output_accounting.go",
    "openai_gateway_messages_anthropic_native.go", "openai_gateway_response_handling.go",
    "upstream_response_model.go",
)]


def git(*args, cwd=ROOT):
    return subprocess.check_output(["git", *args], cwd=cwd, text=True).strip()


def write_json(path, value):
    path.write_text(json.dumps(value, indent=2) + "\n")


def test_blobs(tree):
    paths = git("ls-files", "--", "backend/internal/service/*_test.go",
                "backend/internal/repository/*_test.go", cwd=tree).splitlines()
    return dict(zip(paths, git("hash-object", "--", *paths, cwd=tree).splitlines()))


def prepare(phase, evidence):
    if os.environ.get("GITHUB_ACTIONS") != "true" or os.environ.get("CI") != "true":
        raise ValueError("this acceptance runner executes only in GitHub Actions CI")
    expected = os.environ["EXPECTED_HEAD_SHA"]
    if not re.fullmatch(r"[0-9a-f]{40}", expected) or git("rev-parse", "HEAD") != expected:
        raise ValueError("checkout must be the exact full candidate SHA")
    if git("status", "--porcelain"):
        raise ValueError("candidate checkout must be clean")
    manifest = {"phase": phase, "candidate": expected, "candidate_tree": git("rev-parse", "HEAD^{tree}"),
                "github_ref": os.environ.get("GITHUB_REF"), "github_head_ref": os.environ.get("GITHUB_HEAD_REF"),
                "event": os.environ.get("GITHUB_EVENT_NAME"), "run_id": os.environ.get("GITHUB_RUN_ID"),
                "run_attempt": os.environ.get("GITHUB_RUN_ATTEMPT"), "restored": []}
    write_json(evidence / "manifest.json", manifest)
    candidate_tests = test_blobs(ROOT)
    tree = ROOT
    baseline = None
    if phase.endswith("-red"):
        baseline, paths = (R2_BASE, R2_SOURCE) if phase == "r2-red" else (R3_BASE, R3_SOURCE)
        tree = Path(os.environ["RUNNER_TEMP"]) / ("pr1220-" + phase + "-checkout")
        subprocess.run(["git", "worktree", "add", "--detach", str(tree), expected], cwd=ROOT, check=True)
        subprocess.run(["git", "restore", "--source=" + baseline, "--", *paths], cwd=tree, check=True)
        for path in paths:
            original = git("rev-parse", baseline + ":" + path)
            actual = git("hash-object", "--", path, cwd=tree)
            if actual != original:
                raise ValueError("restored blob mismatch: " + path)
            manifest["restored"].append({"path": path, "baseline_blob": original,
                                         "tested_blob": actual, "candidate_blob": git("rev-parse", expected + ":" + path)})
        if set(git("diff", "--name-only", cwd=tree).splitlines()) != set(paths):
            raise ValueError("RED may change only the named production paths")
    tested_tests = test_blobs(tree)
    if candidate_tests != tested_tests:
        raise ValueError("RED and GREEN must retain all candidate test blobs unchanged")
    required = (["backend/internal/repository/user_rpm_cache_clock_test.go",
                 "backend/internal/repository/user_rpm_cache_clock_integration_test.go"]
                if phase.startswith("r2-") or phase == "redis-green" else
                ["backend/internal/service/json_marker_semantics_test.go",
                 "backend/internal/service/json_marker_stream_test.go"])
    if not all(path in tested_tests for path in required):
        raise ValueError("required regression file missing")
    if phase == "r3-red":
        # Retain the unused candidate helper explicitly; no repaired caller is
        # backported into RED and all eight affected callers use baseline blobs.
        helper = "backend/internal/service/json_marker.go"
        candidate_helper = git("rev-parse", expected + ":" + helper)
        if git("hash-object", "--", helper, cwd=tree) != candidate_helper:
            raise ValueError("candidate-only helper changed")
        manifest["retained_candidate_helper"] = {"path": helper, "blob": candidate_helper}
    manifest.update({"baseline": baseline, "tested_checkout": str(tree),
                     "tested_head": git("rev-parse", "HEAD", cwd=tree),
                     "tested_diff": git("diff", "--raw", cwd=tree),
                     "test_blobs": tested_tests, "prepared": True})
    write_json(evidence / "manifest.json", manifest)
    (evidence / "tested.diff").write_text(git("diff", "--binary", cwd=tree) + "\n")
    return tree


def verify_after(tree, evidence):
    manifest = json.loads((evidence / "manifest.json").read_text())
    for checkout in {ROOT, tree}:
        if git("rev-parse", "HEAD", cwd=checkout) != manifest["candidate"]:
            raise ValueError("candidate HEAD changed during test execution")
    if git("status", "--porcelain"):
        raise ValueError("clean candidate changed during test execution")
    if (test_blobs(tree) != manifest["test_blobs"] or
            git("diff", "--raw", cwd=tree) != manifest["tested_diff"] or
            git("ls-files", "--others", "--exclude-standard", cwd=tree)):
        raise ValueError("tested sources or tests changed during execution")
    for restored in manifest["restored"]:
        if git("hash-object", "--", restored["path"], cwd=tree) != restored["tested_blob"]:
            raise ValueError("restored production blob changed during execution")
    write_json(evidence / "post-test-identity.json", {"candidate": manifest["candidate"], "unchanged": True})


def run_suite(tree, evidence, suite):
    target = evidence / suite
    target.mkdir()
    package, roots = SUITES[suite]
    tags = "integration" if suite == "redis-green" else "unit"
    pattern = "^(" + "|".join(roots) + ")$"
    command = ["go", "test", "-race", "-json", "-tags=" + tags, "./internal/" + package.rsplit("/", 1)[1],
               "-run", pattern, "-count=1", "-timeout=15m"]
    write_json(target / "command.json", {"cwd": str(tree / "backend"), "command": command})
    with (target / "stdout.jsonl").open("w") as stdout, (target / "stderr.log").open("w") as stderr:
        result = subprocess.run(command, cwd=tree / "backend", stdout=stdout, stderr=stderr)
    (target / "exit.txt").write_text(str(result.returncode) + "\n")
    raw = (target / "stdout.jsonl").read_text()
    log = []
    for line in raw.splitlines():
        try:
            log.append(json.loads(line).get("Output", ""))
        except (ValueError, AttributeError):
            log.append(line + "\n")
    (target / "stdout.log").write_text("".join(log))
    try:
        report = validate(raw, (target / "stderr.log").read_text(), result.returncode, suite)
    except (ValueError, KeyError, TypeError) as exc:
        report = {"suite": suite, "accepted": False, "error": str(exc)}
    write_json(target / "oracle.json", report)
    print(json.dumps(report), flush=True)
    return report["accepted"]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("phase", choices=("r2-red", "r2-green", "r3-red", "r3-green", "redis-green"))
    args = parser.parse_args()
    evidence = Path(os.environ["EVIDENCE_DIR"]).resolve()
    evidence.mkdir(parents=True, exist_ok=True)
    status = 1
    try:
        tree = prepare(args.phase, evidence)
        if args.phase == "redis-green":
            expected_pg = "postgres://fixture:fixture@127.0.0.1:15432/sub2api_test?sslmode=disable&TimeZone=UTC"
            if (os.environ.get("SUB2API_TEST_POSTGRES_DSN") != expected_pg or
                    os.environ.get("SUB2API_TEST_REDIS_URL") != "redis://127.0.0.1:16379/0"):
                raise ValueError("only the existing isolated CI fixture endpoints are permitted")
        suites = [args.phase, "contracts"] if args.phase == "r2-green" else [args.phase]
        accepted = [run_suite(tree, evidence, suite) for suite in suites]
        verify_after(tree, evidence)
        status = int(not all(accepted))
    except Exception:
        (evidence / "runner-error.log").write_text(traceback.format_exc())
        traceback.print_exc()
    finally:
        (evidence / "runner-exit.txt").write_text(str(status) + "\n")
    return status


if __name__ == "__main__":
    raise SystemExit(main())
