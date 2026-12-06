"""CI-only: exact credential-status regression results, never arbitrary nonzero."""
import json
from collections import Counter
from pathlib import Path
import sys

side, folder = sys.argv[1:]
assert side in ("red", "green")
root = Path(folder)
raw = (root / "tests.jsonl").read_text()
stderr = (root / "tests.stderr").read_text()
rows = [json.loads(line) for line in raw.splitlines()]
status = int((root / "exitcode.txt").read_text())
assert rows, "missing completed Go evidence"
assert not any(r.get("Action") in ("skip", "build-fail") for r in rows)
for text in ("build failed", "setup failed", "no tests to run", "no test files", "undefined:",
             "panic:", "fatal error:", "warning: data race", "race detected", "signal:",
             "test timed out", "out of memory", "segmentation fault"):
    assert text not in (raw + stderr).lower(), text

handler = "github.com/Wei-Shaw/sub2api/internal/handler"
service = "github.com/Wei-Shaw/sub2api/internal/service"
codes = ("invalid_credentials", "credential_invalid", "invalid_api_key", "api_key_disabled")
modes = ("http_acceleration", "ctx_pool", "passthrough")
network = "TestIssue1126CredentialStatusHandshakeEntrances"
owner = "TestIssue1126CredentialStatusOwner"
required = [(handler, network + "/" + mode + "/" + code + "/" + refresh)
            for mode in modes for code in codes for refresh in ("with_refresh", "without_refresh")]
required += [(service, owner + "/" + code + "/" + refresh)
             for code in codes for refresh in ("with_refresh", "without_refresh")]
counts = Counter((r.get("Package"), r.get("Test"), r.get("Action")) for r in rows)
started = {(p, t) for p, t, a in counts if t and a == "run"}
finished = {(p, t) for p, t, a in counts if t and a in ("pass", "fail")}
assert started == finished and started, "unfinished tests"
assert all(counts[p, t, "run"] == 1 and counts[p, t, "pass"] + counts[p, t, "fail"] == 1
           for p, t in started), "duplicate test execution"
terminals = [r for r in rows if not r.get("Test") and r.get("Action") in ("pass", "fail")]
assert len(terminals) == 2 and {r.get("Package") for r in terminals} == {handler, service}

if side == "red":
    assert status == 1 and all(r["Action"] == "fail" for r in terminals)
    expected_failed = {(handler, network), (service, owner)}
    for package, name in required:
        expected = "fail" if name.endswith("/with_refresh") else "pass"
        assert counts[package, name, expected] == 1, (name, expected)
        if expected == "fail":
            marker = "ISSUE1126_CREDENTIAL_OWNER_VISIBLE_ERROR" if package == service else "ISSUE1126_CREDENTIAL_VISIBLE_ERROR"
            assert any(r.get("Package") == package and r.get("Test") == name and
                       marker in r.get("Output", "") for r in rows), (name, marker)
            expected_failed.add((package, name))
    actual_failed = {(r.get("Package"), r["Test"]) for r in rows
                     if r.get("Test") and r.get("Action") == "fail"}
    assert actual_failed == expected_failed, "unexpected failure is not credential-state evidence"
    # The Go fixture uses a single t.Run with slash-containing leaf names;
    # those names do not create separately executed intermediate parent tests.
    expected_started = set(required) | {(handler, network), (service, owner)}
    assert started == expected_started, "unexpected RED selection"
    verdict = "RED: 16 specified visible-error assertion failures; 16 no-refresh controls passed."
else:
    assert status == 0 and not any(r.get("Action") == "fail" for r in rows)
    assert all(r["Action"] == "pass" for r in terminals)
    required += [(service, "TestIssue1126SharedHandshakeCredentialState/" + name) for name in (
        "invalidated", "revoked", "normalized_revocation", "refreshable", "access_token_invalid",
        "invalid_credentials", "credential_invalid", "invalid_api_key", "api_key_disabled",
        "credential_proxy_header", "proxy_header", "proxy_code", "generic_authentication",
        "ip_policy", "wrapped_capacity", "html", "empty", "duplicate_code")]
    required += [(service, "TestIssue1126RecoverableAuthRefreshRequiresFreshValidationAndEventFence/" + name)
                 for name in ("verified", "refresh_failed", "verification_failed", "new_revocation",
                              "new_recoverable_event", "new_credentials", "new_runtime_block")]
    required += [(service, "TestIssue1126RecoveryProbeRevocationSnapshotBarrier/" + name)
                 for name in ("current", "new_credentials", "new_event", "new_proxy", "manual_pause")]
    required += [(service, "TestIssue1126OrdinaryFreshProbeKeepsRevocationHandling"),
                 (service, "TestFetchCodexModelsManifestOAuth401TokenRevokedDisablesAccount")]
    for package, name in required:
        assert counts[package, name, "run"] == counts[package, name, "pass"] == 1, name
    accelerated = [(p, t) for p, t in started
                   if p == service and t.startswith("TestIssue1126AcceleratedHandshakeStateExactlyOnce/")]
    assert len(accelerated) == 2 and all(counts[p, t, "pass"] == 1 for p, t in accelerated)
    verdict = f"GREEN: {len(required)} required named cases and both accelerated exactly-once controls passed."

(root / "verdict.txt").write_text(verdict + "\n")
print(verdict)
