"""Require actual behavioral RED and complete named GREEN; never accept missing tests."""
import json
from pathlib import Path
import sys

side, folder = sys.argv[1:]
root = Path(folder)
raw = (root / "tests.jsonl").read_text()
rows = [json.loads(line) for line in raw.splitlines() if line.startswith("{")]
code = int((root / "exitcode.txt").read_text())
assert rows, "missing Go JSON output"
assert not any(r.get("Action") in ("build-fail", "skip") for r in rows), "build failure or skipped oracle"
for forbidden in ("[build failed]", "no tests to run", "[no test files]", "WARNING: DATA RACE", "panic:"):
    assert forbidden not in raw, forbidden
handler_package = "github.com/Wei-Shaw/sub2api/internal/handler"
service_package = "github.com/Wei-Shaw/sub2api/internal/service"
positive = ["direct_quota", "buffered_error", "buffered_failed"]
handler = "TestIssue1099HandlerSamePOST/"
if side == "red":
    assert code == 1, f"expected behavioral RED exit 1, got {code}"
    expected = {handler + name for name in positive}
    expected_failures = expected | {"TestIssue1099HandlerSamePOST"}
    failed_tests = {r.get("Test") for r in rows if r.get("Action") == "fail" and r.get("Test")}
    assert failed_tests == expected_failures, failed_tests
    packages = [r for r in rows if r.get("Action") in ("pass", "fail") and not r.get("Test")]
    assert len(packages) == 1 and packages[0].get("Package") == handler_package and packages[0]["Action"] == "fail", packages
    assert {r.get("Test") for r in rows if r.get("Action") == "run"} == expected_failures
    for name in positive:
        events = [r for r in rows if r.get("Package") == handler_package and r.get("Test") == handler + name]
        assert sum(r.get("Action") == "run" for r in events) == 1, name
        assert sum(r.get("Action") == "fail" for r in events) == 1, name
        assert not any(r.get("Action") in ("pass", "skip") for r in events), name
        text = "".join(r.get("Output", "") for r in events)
        assert "ISSUE1099_SAME_POST" in text, text
    print("RED：固定旧 production 三项真实网络行为均在预期断言失败；无编译失败/跳过/空测试。")
else:
    assert side == "green" and code == 0, f"GREEN exit={code}"
    assert not any(r.get("Action") == "fail" for r in rows), "failed candidate test"
    cases = positive + ["handshake_state", "created_committed", "body_committed", "turn_state", "budget_zero", "no_eligible", "cancel", "close", "timeout", "status_conflict", "bound_resource", "hosted_tool", "generic_error", "known_usage", "known_usage_no_id", "regional_sent", "next_tool_turn"]
    required = [handler + name for name in cases]
    required += ["TestIssue1099StreamQuotaContextGuards/" + name for name in ("portable", "no_replay", "owner", "anchor", "turn_state", "cached_turn_state", "preferred_connection", "committed", "cancel")]
    required += ["TestIssue1099StreamQuotaStatusEvidence", "TestIssue1077HandshakeAccountRejection", "TestIssue1077StreamQuotaHasOneSafeTerminal", "TestIssue1077StreamQuotaPreservesObservedUsage", "TestIssue1077RegionalFinalizerOnlyCertifiedUnsentHandshake", "TestIssue1077RegionalReplacementRequiresFreshBoundIdentity", "TestIssue1077HandshakeContextGuards", "TestOpenAIWSSSEIncompleteControlMetadataDoesNotCommitSuccess"]
    required += ["TestIssue1077HandlerSamePOST/" + name for name in ("stream_quota", "credential", "quota", "function", "prewarm", "metered", "cancel_hold_unknown", "budget_zero", "B_rejected", "client_cancel", "committed", "relay", "bare", "proxy", "quota_conflict", "bound_vector_store", "bound_container")]
    for name in required:
        package = handler_package if "HandlerSamePOST" in name else service_package
        events = [r for r in rows if r.get("Package") == package and r.get("Test") == name]
        assert sum(r.get("Action") == "run" for r in events) == 1, name
        assert sum(r.get("Action") == "pass" for r in events) == 1, name
    packages = [r.get("Package") for r in rows if r.get("Action") == "pass" and not r.get("Test")]
    assert sorted(packages) == sorted([handler_package, service_package]), packages
    print(f"GREEN：{len(required)} 项指定验收及原有约束通过；race detector 开启。")
