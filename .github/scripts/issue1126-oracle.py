"""Remote-only evidence check: exact named cases, behavioral RED, no build/skip."""
import json
from pathlib import Path
import sys

side, folder = sys.argv[1:]
root = Path(folder)
raw = (root / "tests.jsonl").read_text()
rows = [json.loads(line) for line in raw.splitlines() if line.startswith("{")]
code = int((root / "exitcode.txt").read_text())
assert rows, "missing Go JSON events"
assert not any(r.get("Action") in ("build-fail", "skip") for r in rows), "build failure or skipped oracle"
for forbidden in ("[build failed]", "no tests to run", "[no test files]", "WARNING: DATA RACE", "panic:"):
    assert forbidden not in raw, forbidden
handler = "github.com/Wei-Shaw/sub2api/internal/handler"
service = "github.com/Wei-Shaw/sub2api/internal/service"
repository = "github.com/Wei-Shaw/sub2api/internal/repository"
network = "TestIssue1126HandlerFullHistorySamePOST"
red_cases = [network + "/" + name for name in (
    "assistant_credential", "tools_quota", "encrypted_buffered_error", "combined_buffered_failed")]
if side in ("auth_red", "auth_green"):
    prefix = "TestIssue1126RecoveryProbeRevocationSnapshotBarrier"
    children = [prefix + "/" + name for name in ("current", "new_credentials", "new_event", "new_proxy", "manual_pause")]
    action = "fail" if side == "auth_red" else "pass"
    assert code == (1 if side == "auth_red" else 0), (side, code)
    expected = set(children + [prefix])
    if side == "auth_red":
        assert {r.get("Test") for r in rows if r.get("Test") and r.get("Action") == "fail"} == expected
    else:
        assert not any(r.get("Action") == "fail" for r in rows)
        children += ["TestIssue1126OrdinaryFreshProbeKeepsRevocationHandling", "TestFetchCodexModelsManifestOAuth401TokenRevokedDisablesAccount"]
    for name in children:
        events = [r for r in rows if r.get("Package") == service and r.get("Test") == name]
        assert sum(r.get("Action") == "run" for r in events) == 1, name
        assert sum(r.get("Action") == action for r in events) == 1, name
        if side == "auth_red":
            assert "recovery validation must not call generic SetError" in "".join(r.get("Output", "") for r in events), name
    print(f"{side.upper()}: actual HTTP probe barrier and preserved ordinary revocation policy.")
    sys.exit(0)
if side == "red":
    assert code == 1, f"expected assertion RED exit=1, got {code}"
    expected = set(red_cases + [network])
    assert {r.get("Test") for r in rows if r.get("Test") and r.get("Action") == "run"} == expected
    assert {r.get("Test") for r in rows if r.get("Test") and r.get("Action") == "fail"} == expected
    for name in red_cases:
        events = [r for r in rows if r.get("Package") == handler and r.get("Test") == name]
        assert sum(r.get("Action") == "run" for r in events) == 1, name
        assert sum(r.get("Action") == "fail" for r in events) == 1, name
        text = "".join(r.get("Output", "") for r in events)
        assert "B must be reached in the original POST" in text, text
    print("RED: four fixed-production real-network failures at the identical B-reached assertion.")
else:
    assert side in ("green", "repository") and code == 0, f"{side} exit={code}"
    assert not any(r.get("Action") == "fail" for r in rows), "candidate test failure"
    if side == "repository":
        prefix = "TestIssue1126RecoverableAuthRepositoryCandidatesAndFencedRecovery"
        required = [(repository, prefix)] + [(repository, prefix + "/" + name) for name in (
            "none", "revoked", "new_event", "new_credentials", "manual_pause")]
        required += [(repository, "TestIssue1126RecoverableAuthProbeRevocationCAS/" + name)
                     for name in ("current", "new_credentials", "new_event", "new_proxy", "manual_pause")]
    else:
        required = [(handler, network + "/" + shape + "_" + refusal)
                    for shape in ("assistant", "tools", "encrypted", "combined")
                    for refusal in ("credential", "quota", "direct_error", "buffered_error", "buffered_failed")]
        required += [(handler, network + "/" + name) for name in (
            "combined_credential_acceleration_off", "combined_credential_acceleration_on",
            "combined_quota_acceleration_off", "combined_quota_acceleration_on",
            "owner_optout_and_legacy", "known_usage", "budget_zero", "no_eligible", "cancel", "delivered",
            "unknown_execution", "resource", "pointer_only", "generic_401", "short_throttle")]
        http_terminal = "TestIssue1126HandlerHTTPStreamTerminalMatrix/"
        required += [(handler, http_terminal + "combined_" + rejection + "_" + delivery + "_" + envelope + "_acceleration_off")
                     for rejection in ("credential", "quota") for delivery in ("direct", "buffered")
                     for envelope in ("error", "failed")]
        required += [(handler, http_terminal + name) for name in (
            "strict_credential_no_replay", "unknown_401_no_replay", "delivered_no_replay")]
        native = "TestIssue1126NativeFullHistorySameConnection/"
        required += [(handler, native + mode + "/" + refusal) for mode in ("ctx_pool", "passthrough")
                     for refusal in ("credential", "quota", "buffered_failed", "later_tool_turn", "B_ciphertext_rejected")]
        required += [(handler, "TestIssue1126NativeQuotaRejectedUsage/" + mode + "/" + refusal)
                     for mode in ("ctx_pool", "passthrough")
                     for refusal in ("known_usage", "known_usage_no_id", "explicit_zero_usage", "buffered_failed",
                                     "empty_usage", "null_usage", "unrelated_usage", "string_usage", "negative_usage", "fractional_usage", "overflow_usage")]
        required += [(handler, "TestIssue1126NativeHistorySourceProvenance/" + mode + "/" + refusal)
                     for mode in ("ctx_pool", "passthrough")
                     for refusal in ("conversation_origin", "conversation_id_origin", "file_search_origin", "later_tool_turn")]
        required += [(service, name) for name in (
            "TestIssue1126SharedHandshakeCredentialState", "TestIssue1126AcceleratedHandshakeStateExactlyOnce",
            "TestIssue1126HistoryFlagMatrix", "TestIssue1126CurrentTurnHistoryReconstruction",
            "TestIssue1126FullHistoryResourceAndToolBoundaries", "TestIssue1126HistorySourceDependencySurvivesPreviousPointer",
            "TestIssue1126QuotaUsageEvidence")]
        required += [(service, "TestIssue1126QuotaResetErrorEnvelope/" + name) for name in (
            "top_level", "nested_seconds", "nested_string_seconds", "nested_absolute", "top_level_priority",
            "unknown_top_level", "null_top_level", "invalid_top_level", "top_level_without_reset",
            "unknown_nested", "not_failed", "no_event_type", "no_recursive_search")]
        required += [(service, "TestIssue1126HTTPQuotaResetObservationScope/" + name) for name in (
            "no_headers", "expired_weekly", "fresh_weekly", "invalid_weekly",
            "nonweekly", "missing_receipt", "native_ws", "top_level")]
        required += [(service, "TestIssue1126HTTPQuotaResetMixedWindowScope/" + window + "_weekly/" + name)
                     for window in ("primary", "secondary") for name in (
                         "mixed_explicit_5h", "mixed_no_event_window", "mixed_weekly99", "mixed_weekly_zero",
                         "explicit_5h_only", "explicit_weekly_only", "both_expired", "neighbor_low",
                         "neighbor_unknown", "neighbor_missing_reset", "neighbor_unidentified", "neighbor_duplicate",
                         "event_null", "event_string")]
        required += [(service, "TestIssue1126NativeWSPassthroughObservationScope")]
        required += [(service + "/openai_ws_v2", "TestIssue1126BufferedRateLimitsDeliveryBoundary/" + name)
                     for name in ("rejected", "delivered")]
        recovery = "TestIssue1126RecoverableAuthRefreshRequiresFreshValidationAndEventFence/"
        required += [(service, recovery + name) for name in (
            "verified", "refresh_failed", "verification_failed", "new_revocation", "new_recoverable_event",
            "new_credentials", "new_runtime_block")]
        required += [(service, "TestIssue1126RecoveryProbeRevocationSnapshotBarrier/" + name)
                     for name in ("current", "new_credentials", "new_event", "new_proxy", "manual_pause")]
        required += [(service, "TestIssue1126OrdinaryFreshProbeKeepsRevocationHandling")]
    for package, name in required:
        events = [r for r in rows if r.get("Package") == package and r.get("Test") == name]
        assert sum(r.get("Action") == "run" for r in events) == 1, name
        assert sum(r.get("Action") == "pass" for r in events) == 1, name
    print(f"{side.upper()}: {len(required)} mandatory named cases passed on the recorded candidate.")
