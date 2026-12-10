#!/usr/bin/env python3
"""Remote-only issue 1285 evidence: HTTP assertion RED, then candidate GREEN.

The baseline is a separate checkout. Only the baseline-compatible route test is
copied into it; candidate production code is never reverted to manufacture RED.
"""

import argparse
import json
from pathlib import Path
import shutil
import subprocess


def run(command, cwd, output, name):
    with (output / f"{name}.log").open("w") as log:
        result = subprocess.run(command, cwd=cwd, stdout=log, stderr=subprocess.STDOUT)
    (output / f"{name}.command.json").write_text(json.dumps({
        "cwd": str(cwd), "command": command, "exit_code": result.returncode,
    }, indent=2) + "\n")
    return result.returncode


def events(path):
    result = []
    for line in path.read_text().splitlines():
        try:
            result.append(json.loads(line))
        except json.JSONDecodeError:
            pass  # Compiler stderr is retained verbatim in the raw log.
    return result


def require_passed(output, name, expected):
    observed = events(output / f"{name}.log")
    passed = {e.get("Test") for e in observed if e.get("Action") == "pass"}
    missing = set(expected) - passed
    if missing:
        raise SystemExit(f"{name}: missing passing business tests: {sorted(missing)}")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--candidate", type=Path, required=True)
    parser.add_argument("--baseline", type=Path, required=True)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args()
    candidate, baseline, output = (p.resolve() for p in (args.candidate, args.baseline, args.output))
    output.mkdir(parents=True, exist_ok=True)
    identities = {}
    for label, root in (("candidate", candidate), ("baseline", baseline)):
        identities[label] = subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()
    (output / "heads.json").write_text(json.dumps(identities, indent=2) + "\n")
    test = Path("backend/internal/server/routes/video_tasks_test.go")
    shutil.copyfile(candidate / test, baseline / test)
    command = ["go", "test", "-p=2", "-tags=unit", "./internal/server/routes",
               "-run", "^TestVideoTaskRoutesRequireSession$", "-count=1", "-json", "-timeout=5m"]
    code = run(command, baseline / "backend", output, "red")
    observed = events(output / "red.log")
    failed = {e.get("Test") for e in observed if e.get("Action") == "fail"}
    text = "".join(e.get("Output", "") for e in observed)
    if code == 0 or "TestVideoTaskRoutesRequireSession" not in failed or not all(
        marker in text for marker in ("expected: 401", "actual  : 404", "video task metadata must be behind the session boundary")
    ) or any(marker in text for marker in ("[build failed]", "panic:")):
        raise SystemExit("RED requires the missing session-protected HTTP route assertion; compilation/infrastructure failure is not RED")
    green = ["go", "test", "-race", "-p=2", "-tags=unit", "./internal/server/routes", "./internal/server/middleware", "./internal/handler", "./internal/service",
             "-run", "^(TestVideoTask|TestOpenAIVideoLifecycle)", "-count=1", "-json", "-timeout=10m"]
    if run(green, candidate / "backend", output, "green"):
        raise SystemExit("candidate business regressions failed; inspect green.log")
    require_passed(output, "green", [
        "TestVideoTaskRoutesRequireSession", "TestVideoTaskListUsesSessionOwnerAndExplicitUTC",
        "TestVideoTaskInvalidFiltersDoNotQueryRepository", "TestVideoTaskDetailHidesMissingAndForeignRecords",
        "TestVideoTaskHandlersRequireSubject", "TestVideoTaskCaptureRedactsBeforeTruncatingAndSurvivesDisconnect",
        "TestOpenAIVideoLifecycle",
        "TestVideoTaskReceiptsNormalizeProtocolsWithoutExposingSources", "TestVideoTaskCompletionIsNotMediaAvailability",
        "TestVideoTaskOutputIdentitySurvivesSignatureRotation", "TestVideoTaskOutputQuerySelectorsCannotSwapFiles",
        "TestVideoTaskDTOHidesNativeIdentityAndRedactsLabels",
        "TestVideoTaskMediaBlocksPrivateAddressesAndUnsafeURLs", "TestVideoTaskMediaRejectsRedirectsTypesAndSizeWithoutCredentials",
        "TestVideoTaskMediaPinsPublicDNSAndRejectsMixedAnswers", "TestVideoTaskPanelReadKeepsCallerCancellation",
        "TestVideoTaskReadPinsOriginalGroupAndRejectsRevocation", "TestVideoTaskOwnerRouteCannotCrossUserOrKey",
        "TestVideoTaskOctetStreamRequiresVideoContainer",
        "TestVideoTaskContentRequiresOwnerAndNeverRedirects", "TestVideoTaskBoundedCaptureDoesNotForwardOversizedBodies",
        "TestVideoTaskGatewayReaderUsesOnlyGETAndSameOutput",
        "TestVideoTaskBufferedResponseFraming",
    ])
    integration = ["go", "test", "-p=2", "-tags=integration", "./internal/repository", "-run",
                   "^TestVideoTask(HistoryOwnerFiltersAndIdempotence|DelayedObservationDoesNotInventDuration)$", "-count=1", "-json", "-timeout=10m"]
    if run(integration, candidate / "backend", output, "postgres"):
        raise SystemExit("candidate database regression failed; inspect postgres.log")
    require_passed(output, "postgres", ["TestVideoTaskHistoryOwnerFiltersAndIdempotence", "TestVideoTaskDelayedObservationDoesNotInventDuration"])
    if run(["go", "build", "-p=2", "-o", str(output / "sub2api-server"), "./cmd/server"],
           candidate / "backend", output, "production-build"):
        raise SystemExit("ordinary production compilation failed; inspect production-build.log")
    # The compiled binary is verification output, not a release artifact.
    (output / "sub2api-server").unlink()
    (output / "result.json").write_text(json.dumps({"behavior_red": True, "behavior_green": True,
        "postgres_green": True, "production_build": True, **identities}, indent=2) + "\n")


if __name__ == "__main__":
    main()
