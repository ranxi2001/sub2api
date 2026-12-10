#!/usr/bin/env python3
"""Remote-only real-handler acceptance regression on old and candidate source."""
import argparse
import json
from pathlib import Path
import shutil
import subprocess


def run(command, root, output, name):
    with (output / f"{name}.log").open("w") as log:
        code = subprocess.run(command, cwd=root / "backend", stdout=log, stderr=subprocess.STDOUT).returncode
    (output / f"{name}.command.json").write_text(json.dumps({"command": command, "cwd": str(root / "backend"), "exit_code": code}, indent=2) + "\n")
    events = []
    for line in (output / f"{name}.log").read_text().splitlines():
        try:
            events.append(json.loads(line))
        except json.JSONDecodeError:
            pass  # Raw compiler/infrastructure output is retained, never RED proof.
    return code, events


def main():
    parser = argparse.ArgumentParser()
    for argument in ("candidate", "baseline", "output"):
        parser.add_argument(f"--{argument}", type=Path, required=True)
    args = parser.parse_args()
    candidate, baseline, output = (p.resolve() for p in (args.candidate, args.baseline, args.output))
    output.mkdir(parents=True, exist_ok=True)
    heads = {name: subprocess.check_output(["git", "rev-parse", "HEAD"], cwd=root, text=True).strip()
             for name, root in (("candidate", candidate), ("baseline", baseline))}
    if heads["baseline"] != "fdfad345441185f079834b9c2e81c8a507ef1a0d":
        raise SystemExit("Unexpected acceptance baseline")
    (output / "heads.json").write_text(json.dumps(heads, indent=2) + "\n")
    # Only the new test overlays the isolated old checkout. It uses pre-existing
    # handler/cache fixtures and interfaces; production source is not reverted.
    test = Path("backend/internal/handler/video_task_acceptance_test.go")
    shutil.copyfile(candidate / test, baseline / test)
    base_command = ["go", "test", "-p=2", "-tags=unit", "./internal/handler", "-count=1", "-json", "-timeout=5m"]
    code, events = run(base_command + ["-run", "^TestVideoTaskHistoryPreservesAcceptance$/^cancelled$"], baseline, output, "history-red")
    failed = {e.get("Test") for e in events if e.get("Action") == "fail"}
    messages = "".join(e.get("Output", "") for e in events)
    if code == 0 or "TestVideoTaskHistoryPreservesAcceptance/cancelled" not in failed or not all(
        marker in messages for marker in ("expected: 202", "actual  : 502", "history must not change accepted video acknowledgement")
    ) or any(marker in messages for marker in ("[build failed]", "panic:")):
        raise SystemExit("Expected business RED: accepted POST becomes 502 after history-induced cancellation; compilation/skips are not RED")
    code, events = run(base_command + ["-race", "-run", "^TestVideoTask(History(PreservesAcceptance|DoesNotDelayReceiptBody)|BufferedAcknowledgements)$"], candidate, output, "history-green")
    expected = {"TestVideoTaskHistoryPreservesAcceptance", "TestVideoTaskHistoryDoesNotDelayReceiptBody"}
    expected.update("TestVideoTaskHistoryPreservesAcceptance/" + case for case in
                    ("none", "none_cancelled", "healthy", "failure", "blocked", "timeout", "cancelled", "blocked_cancelled"))
    expected.add("TestVideoTaskBufferedAcknowledgements")
    expected.update("TestVideoTaskBufferedAcknowledgements/" + protocol for protocol in ("grok", "seedance", "minimax", "wan"))
    passed = {e.get("Test") for e in events if e.get("Action") == "pass"}
    if code or expected - passed:
        raise SystemExit(f"Candidate acceptance regressions did not all pass: {sorted(expected - passed)}")
    (output / "result.json").write_text(json.dumps({**heads, "acceptance_red": True, "acceptance_green": True,
        "cases": sorted(expected), "boundary": "Actual handler and local HTTP server; synthetic upstream/cache/history, no paid requests"}, indent=2) + "\n")


if __name__ == "__main__":
    main()
