"""Validate the unchanged PR1121 oracle; infrastructure failures never count as RED."""

import json
import re
import sys
from collections import Counter, defaultdict
from pathlib import Path


HANDLER = "github.com/Wei-Shaw/sub2api/internal/handler"
SERVICE = "github.com/Wei-Shaw/sub2api/internal/service"
TERMINAL = "TestGatewayMessagesClaudeRecoveryTerminalBudget"
COMPAT = "TestGatewayMessagesClaudeRecoveryCompatibility"
INITIAL_SAFETY = "TestGatewayMessagesClaudeInitialSafetyRejection"
INITIAL_SAFETY_CASES = (
    "safety_error", "cyber_policy", "content_policy_violation", "content_policy_error",
    "safety_violation", "normalized_type", "after_keepalive", "write_failure", "flush_failure",
    "write_failure_after_keepalive", "recovery_disabled",
    "empty_stream_control", "retryable_http_control", "text_only_error_control",
)
TERMINAL_CASES = (
    "safety_before_keepalive", "safety_after_keepalive", "protocol_exhausted",
    "empty_stream", "first_read_failure", "resend_transport_failure",
    "safety_after_measured_usage",
)
COMPAT_CASES = (
    "ordinary_success", "native_tool_success", "recovered_final_usage",
    "disabled_guard", "unconsumed_failover",
)
SERVICE_ROOTS = {
    "TestClaudeToolRecovery" + suffix for suffix in (
        "Validation", "Policy", "Forward", "RoundTrip", "MalformedThenContinuation",
        "HoldKeepaliveCancel", "TerminalDeliveryFailure", "LimitsReleaseExactBytes",
        "DoesNotRetryAfterDelivery", "IdleAndTruncation",
        "RefusesSemanticErrorAndMixedCalls", "ResendHeaderWaitKeepalive",
    )
}


def require(condition, message):
    if not condition:
        raise SystemExit(message)


def verify(mode, directory):
    require(mode in ("red", "green"), "unknown evidence mode")
    evidence = Path(directory)
    status = int((evidence / "exitcode.txt").read_text().strip())
    rows = [json.loads(line) for line in (evidence / "test.jsonl").read_text().splitlines()]
    stderr = (evidence / "test.stderr").read_text()
    output = "".join(row.get("Output", "") for row in rows) + stderr
    (evidence / "test.log").write_text(output)
    require(rows, "missing Go test execution")
    require(not re.search(
        r"build failed|setup failed|undefined:|syntax error:|no tests to run|"
        r"panic:|panic_recovered|fatal error:|runtime error:|WARNING: DATA RACE|"
        r"race detected|test timed out|context deadline exceeded|signal:|"
        r"segmentation fault|unexpected fault|out of memory",
        output, re.I,
    ), "compilation, panic, race, timeout or infrastructure failure is not evidence")
    packages = {HANDLER} if mode == "red" else {HANDLER, SERVICE}
    require(all(row.get("Package") in packages for row in rows), "unexpected package/compiler event")
    require(all(row.get("Action") in {"start", "run", "output", "pass", "fail", "pause", "cont"}
                for row in rows), "skip, build failure or unexpected Go action")
    counts = Counter((row["Package"], row.get("Test"), row["Action"]) for row in rows)
    fragments = defaultdict(str)
    for row in rows:
        fragments[(row["Package"], row.get("Test"))] += row.get("Output", "")
    started = {(row["Package"], row["Test"]) for row in rows if row["Action"] == "run"}
    finished = {(row["Package"], row["Test"]) for row in rows
                if row["Action"] in ("pass", "fail") and row.get("Test")}
    require(started == finished, "unfinished or unstarted test")
    for package, name in started:
        require(counts[(package, name, "run")] == 1, f"duplicate RUN: {name}")
        require(sum(counts[(package, name, action)] for action in ("pass", "fail")) == 1,
                f"missing/duplicate terminal: {name}")

    leaves = {f"{root}/passthrough={passthrough}/{case}"
              for root, cases in ((TERMINAL, TERMINAL_CASES), (COMPAT, COMPAT_CASES))
              for passthrough in ("false", "true") for case in cases}
    handler_tests = leaves | {TERMINAL, COMPAT}
    safety_leaves = set()
    if mode == "green":
        safety_leaves = {f"{INITIAL_SAFETY}/passthrough={passthrough}/{case}"
                         for passthrough in ("false", "true") for case in INITIAL_SAFETY_CASES}
        handler_tests |= safety_leaves | {INITIAL_SAFETY}
    require({name for package, name in started if package == HANDLER} == handler_tests,
            "missing or extra handler oracle root/leaf (24 original, plus 28 initial safety in GREEN)")
    red_leaves = {f"{TERMINAL}/passthrough=false/{case}" for case in
                  ("safety_before_keepalive", "empty_stream", "first_read_failure")}
    expected_failed = {(HANDLER, name) for name in red_leaves | {TERMINAL}} if mode == "red" else set()
    actual_failed = {(row["Package"], row["Test"]) for row in rows
                     if row["Action"] == "fail" and row.get("Test")}
    require(actual_failed == expected_failed,
            f"missing/unexpected failures: {actual_failed ^ expected_failed}")
    require(status == (1 if mode == "red" else 0), f"unexpected test exit: {status}")
    for package in packages:
        outcome = "fail" if mode == "red" else "pass"
        require(counts[(package, None, "start")] == 1, f"missing package start: {package}")
        require(counts[(package, None, outcome)] == 1, f"missing package {outcome}: {package}")
        require(sum(counts[(package, None, action)] for action in ("pass", "fail")) == 1,
                f"duplicate package terminal: {package}")
    for name in handler_tests:
        outcome = "fail" if (HANDLER, name) in expected_failed else "pass"
        require(counts[(HANDLER, name, outcome)] == 1, f"missing {outcome}: {name}")
    if mode == "red":
        for name in red_leaves:
            text = fragments[(HANDLER, name)]
            require("forbidden upstream request 3" in text, f"missing observed third request: {name}")
            require("no third request or account switch" in text, f"missing original oracle assertion: {name}")
            require("gateway_claude_recovery_terminal_test.go:" in text,
                    f"failure did not come from retained fixture: {name}")
    else:
        service_names = {name for package, name in started if package == SERVICE}
        require({name.split("/")[0] for name in service_names} == SERVICE_ROOTS,
                "missing or extra service recovery root")
        forward = {f"TestClaudeToolRecoveryForward/{case}/{entry}"
                   for case in ("convert", "retry_native", "retry_convert", "exhausted", "disabled",
                                "native", "refusal", "incomplete", "example", "trailing_example", "tag_explanation")
                   for entry in ("normal", "passthrough")}
        require({name for name in service_names if name.startswith("TestClaudeToolRecoveryForward/")} == forward,
                "missing or extra legacy Forward leaf (expected 22)")
        require(all(counts[(SERVICE, name, "pass")] == 1 for name in service_names),
                "service recovery execution did not pass")
    print(json.dumps({
        "mode": mode, "exitcode": status, "handler_leaves": 24,
        "terminal_pass": 11 if mode == "red" else 14,
        "terminal_fail": 3 if mode == "red" else 0, "compatibility_pass": 10,
        "initial_safety_pass": len(safety_leaves),
        "leaf_outcomes": {name: "fail" if (HANDLER, name) in expected_failed else "pass"
                          for name in sorted(leaves | safety_leaves)},
        "service_roots": len(SERVICE_ROOTS) if mode == "green" else 0,
    }, indent=2))


if __name__ == "__main__":
    verify(*sys.argv[1:])
