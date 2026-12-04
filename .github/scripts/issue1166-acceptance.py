#!/usr/bin/env python3
"""Hosted CI only: run actual packages and reject absent/skipped evidence."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tarfile

ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/Wei-Shaw/sub2api/internal/"
UNIT = {
    "service": [
        "TestOpsErrorReportHTMLPlainSMTPAndResendShareSnapshot",
        "TestOpsErrorReportRedactsMetadataAndRetainsConcreteReasons",
        "TestOpsErrorReportSMTPDeliveryIncludesTextAndHTML",
        "TestOpsErrorReportDeliveryLazyOnceAndFailurePreservesAlert",
        "TestOpsAlertErrorInsightsReuseSnapshotAndSettings",
        "TestOpsAlertErrorInsightsUnavailableDoesNotClaimHealthy",
        "TestOpsAlertErrorInsightsNamesAreSafeAndQualified",
        "TestOpsErrorInsightsRequiresFixedWindowAndMonitoring",
        "TestOpsAlertPlatformTemplatePreview",
        "TestOpsAlertPlatformUncertainResults",
        "TestErrorInsightsSettingsDefaultAndExplicitStatus",
        "TestListUserErrorRequests_ForcesScopeAndRedacts",
        "TestGetUserErrorRequestDetail_OwnershipEnforced",
    ],
    "repository": [
        "TestOpsErrorInsightsOnlyUsesOneSharedAggregateQuery",
        "TestOpsReportMetadataStoresOnlyExplicitBoundaryEvidence",
        "TestOpsInsertErrorLogArgsPreservesExplicitZeroUpstreamStatus",
    ],
    "handler": [
        "TestLogOpsStreamError_RecordsInBandConcurrencyLimit",
        "TestLogOpsStreamError_UpstreamFailureCountsTowardsSLA",
    ],
    "handler/admin": ["TestOpsErrorReportFiltersExactAndValidated"],
}
SQL = {"repository": [
    "TestOpsErrorReportGroupsRoundTripAndObservationSemantics",
    "TestOpsErrorReportUnknownAndUnassignedDoNotConsumeAssignedSlots",
    "TestErrorRequestInsightsHideCollapseAndPagination",
    "TestErrorRequestInsightsLongTail",
    "TestErrorRequestInsightsEntityLongTail",
]}
FRONTEND = [
    "src/router/__tests__/ops-error-report-link.spec.ts",
    "src/views/auth/__tests__/LoginView.spec.ts",
    "src/views/admin/__tests__/UsageView.spec.ts",
    "src/views/admin/ops/utils/__tests__/opsErrorReportLink.spec.ts",
    "src/components/admin/usage/__tests__/ErrorRequestInsights.spec.ts",
    "src/components/common/__tests__/NewFeatureBadge.spec.ts",
]


def require(condition, message):
    if not condition:
        raise RuntimeError(message)


def save(output, name, value):
    (output / name).write_text(json.dumps(value, indent=2, ensure_ascii=False) + "\n")


def run(output, name, command, cwd, env=None):
    save(output, name + ".command.json", {"command": command, "cwd": str(cwd)})
    with (output / (name + ".log")).open("w") as raw:
        with subprocess.Popen(command, cwd=cwd, env=env, stdout=subprocess.PIPE,
                              stderr=subprocess.STDOUT, text=True, errors="replace") as process:
            for line in process.stdout:
                raw.write(line)
                raw.flush()
                print(line, end="", flush=True)
            status = process.wait()
    save(output, name + ".exit.json", {"exit_code": status})
    require(status == 0, f"{name} exited {status}; inspect its raw log")


def go_tests(output, name, tag, expected):
    pattern = "^(" + "|".join(re.escape(test) for tests in expected.values() for test in tests) + ")$"
    run(output, name, ["go", "test", "-json", "-tags=" + tag,
                      *["./internal/" + package for package in expected],
                      "-run", pattern, "-count=1", "-timeout=20m"], ROOT / "backend")
    events = []
    with (output / (name + ".log")).open() as raw:
        for line in raw:
            try:
                event = json.loads(line)
            except json.JSONDecodeError:
                continue  # compiler/setup output is retained in the raw log
            if isinstance(event, dict) and "Action" in event:
                events.append(event)
    with (output / (name + ".jsonl")).open("w") as stream:
        for event in events:
            stream.write(json.dumps(event) + "\n")
    require(not any(e["Action"] in ("skip", "fail") for e in events), f"{name} has skipped/failed evidence")
    passed = {(e.get("Package"), e.get("Test")) for e in events if e["Action"] == "pass"}
    required = {(MODULE + package, test) for package, tests in expected.items() for test in tests}
    require(required <= passed, f"{name} missing named PASS events: {sorted(required - passed)}")
    require(all((MODULE + package, None) in passed for package in expected), f"{name} missing package PASS")
    save(output, name + ".named-results.json", sorted([list(pair) for pair in passed if pair[1]]))


def mail_exports(output):
    for locale in ("en", "zh"):
        for suffix in ("html", "txt", "subject.txt", "eml", "json"):
            path = output / f"issue1166-{locale}.{suffix}"
            require(path.is_file() and path.stat().st_size > 0, f"missing rendered export: {path.name}")
        data = json.loads((output / f"issue1166-{locale}.json").read_text())
        require(data["total"] == 100 and len(data["details"]) == 3, "unexpected synthetic snapshot")
        require(sum(row["count"] for row in data["details"]) + sum(row["count"] for row in data["tails"]) == data["total"], "snapshot count mismatch")
        require(data["details"][0]["url"] != data["details"][1]["url"], "distinct reasons lost their links")


def main():
    require(os.environ.get("GITHUB_ACTIONS") == "true", "execution is restricted to the hosted acceptance workflow")
    mode = sys.argv[1]
    output = Path(os.environ["OPS_REPORT_EVIDENCE_DIR"]).resolve()
    output.mkdir(parents=True, exist_ok=True)
    expected = os.environ["EXPECTED_HEAD_SHA"]
    actual = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=ROOT, text=True).strip()
    require(actual == expected == (output / "head.txt").read_text().strip(), "candidate/artifact SHA mismatch")
    if mode == "backend":
        # Ordinary production entrypoint, without unit/integration/embed tags.
        binary = Path(os.environ["RUNNER_TEMP"]) / "issue1166-server"
        run(output, "toolchain", ["go", "version"], ROOT / "backend")
        run(output, "production-build", ["go", "build", "-trimpath", "-ldflags", "-X main.Commit=" + actual,
                                        "-o", str(binary), "./cmd/server"], ROOT / "backend",
            {**os.environ, "CGO_ENABLED": "0"})
        run(output, "production-build-info", ["go", "version", "-m", str(binary)], ROOT / "backend")
        save(output, "production-build.json", {"head": actual, "entrypoint": "./cmd/server", "tags": [],
                                               "sha256": hashlib.sha256(binary.read_bytes()).hexdigest()})
        go_tests(output, "go-unit", "unit", UNIT)
        go_tests(output, "go-sql", "integration", SQL)
        mail_exports(output)
        # CI-only seeder/oracle; the browser still talks to the exact ordinary
        # production server built above, with real auth/routes/repositories.
        fixture = Path(os.environ["RUNNER_TEMP"]) / "issue1166-fixture"
        run(output, "e2e-fixture-build", ["go", "build", "-tags=issue1166fixture", "-trimpath",
                                        "-o", str(fixture), "./cmd/issue1166-fixture"], ROOT / "backend",
            {**os.environ, "CGO_ENABLED": "0"})
        with tarfile.open(Path(os.environ["RUNNER_TEMP"]) / "issue1166-e2e-binaries.tgz", "w:gz") as archive:
            archive.add(binary, arcname=binary.name)
            archive.add(fixture, arcname=fixture.name)
        save(output, "backend-complete.json", {"head": actual, "required_unit_tests": UNIT, "required_sql_tests": SQL})
    elif mode == "frontend":
        require(json.loads((output / "backend-complete.json").read_text())["head"] == actual, "backend evidence mismatch")
        mail_exports(output)
        run(output, "frontend", ["pnpm", "exec", "vitest", "run", *FRONTEND,
                                 "--maxWorkers=1", "--minWorkers=1", "--no-file-parallelism",
                                 "--reporter=verbose", "--reporter=json", "--outputFile=" + str(output / "frontend.json")], ROOT / "frontend")
        report = json.loads((output / "frontend.json").read_text())
        require(report.get("success") is True, "frontend report not successful")
        for spec in FRONTEND:
            suites = [suite for suite in report["testResults"] if suite["name"].replace("\\", "/").endswith("/" + spec)]
            require(len(suites) == 1 and suites[0].get("assertionResults"), f"missing named suite: {spec}")
            require(all(test["status"] == "passed" for test in suites[0]["assertionResults"]), f"skipped/failed tests in {spec}")
        save(output, "frontend-complete.json", {"head": actual, "specs": FRONTEND})
    elif mode == "verify":
        for phase in ("backend", "frontend"):
            require(json.loads((output / f"{phase}-complete.json").read_text())["head"] == actual, f"missing {phase} completion")
        mail_exports(output)
        ui = json.loads((output / "ui-evidence.json").read_text())
        require(ui["candidate"] == actual and ui["baseline"] == "239c40186d43cd78f35a33345327a9f71bc345ad", "UI revision mismatch")
        require(not ui["errors"] and len(ui["styleChecks"]) == 4, "UI/style evidence incomplete")
        expected_png = {f"{phase}-{locale}.png" for phase in ("before", "after", "mail") for locale in ("en", "zh")}
        require(set(ui["captures"]) == expected_png, "missing captures")
        for name in expected_png:
            require((output / name).read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), f"invalid screenshot: {name}")
        e2e = json.loads((output / "e2e-complete.json").read_text())
        require(e2e["head"] == actual and e2e["real_password_login"] and e2e["full_usage_view"] and e2e["actual_http_postgresql"], "missing real browser/HTTP/DB chain")
        require(e2e["negative_statuses"] == [401, 403, 403] and e2e["count"] == 3, "end-to-end controls/count failed")
        db = json.loads((output / "e2e-db.json").read_text())
        require(db["head"] == actual and db["independent_sql_oracle"] and db["count"] == e2e["count"], "missing independent database oracle")
        require((output / "e2e-usage-admin.png").read_bytes().startswith(b"\x89PNG\r\n\x1a\n"), "missing actual full-page capture")
        manifest = {path.name: hashlib.sha256(path.read_bytes()).hexdigest() for path in output.iterdir() if path.is_file()}
        summary = {"head": actual, "captured_files_sha256": manifest,
                   "remaining_gate": "Human review of synthetic exported mail, full browser/HTTP/DB evidence and native PR screenshot attachments remains pending; existing main CI gates still apply."}
        save(output, "evidence-manifest.json", summary)
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a") as target:
            target.write(f"Issue1166 evidence generated for `{actual}`. Named tests, seven screenshots and the real login/HTTP/PostgreSQL journey verified.\n\nRemaining gate: {summary['remaining_gate']}\n")
    else:
        raise RuntimeError("expected backend, frontend or verify")


if __name__ == "__main__":
    main()
