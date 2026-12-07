"""Require executed PR1220 counterexamples and clean candidate test evidence."""
from collections import Counter
import json
import re

REPOSITORY = "github.com/Wei-Shaw/sub2api/internal/repository"
SERVICE = "github.com/Wei-Shaw/sub2api/internal/service"
R2_ROOTS = (
    "TestUserRPMClockUsesRedisBucketsAcrossInstances",
    "TestUserRPMClockFailureAfterWarmupStaysUnknown",
    "TestUserRPMClockEmptyBatchDoesNotSampleRedis",
)
R3_OPAQUE = "TestR3OpaqueDoneItemRebuildsEmptyTerminalThroughStream"
R3_USAGE = "TestR3AnthropicUsageJSONEncoding"
R3_CONTROL = "TestR3LiteralBackslashAndNonASCIIControls"
R3_ROOTS = (
    R3_OPAQUE, R3_USAGE, R3_CONTROL,
    "TestR3ImageOutputJSONEncoding",
    "TestR3GeminiImageJSONEncoding",
    "TestR3GrokSearchJSONEncodingAndCase",
    "TestR3OpenAIModelAndUsageJSONEncoding",
    "TestR3AnthropicInspectionRecognizesEscapedFields",
    "TestR3TerminalAndImageNormalizationJSONEncoding",
    "TestR3AnthropicRelaysObserveEscapedModelsAndUsage",
)
CONTRACT_ROOTS = (
    "TestSecurityPenaltyConfigSaveSupersedesInFlightReads",
    "TestSecurityPenaltyConfigCacheCopiesAndExpiry",
    "TestSecurityPenaltyConfigRefreshFailuresAreNotCached",
    "TestSecurityPenaltyConfigSaveFailureSemantics",
    "TestSecurityPenaltyConfigPreservesEmptyScopeJSON",
    "TestCoderOpenAIWSClientDialer_DefaultHTTPTransportContract",
    "TestCoderOpenAIWSClientDialer_ProxyTransportTLSHandshakeTimeout",
    *tuple("TestBillingCacheService_CheckRPM_" + suffix for suffix in (
        "OverrideTakesPrecedenceOverGroup", "UserLimitIsGlobalHardCap",
        "OverrideZeroSkipsGroupButUserStillApplies", "OverrideZeroAndUserZeroIsFullyUnlimited",
        "NilOverrideFallsThroughToGroup", "OverrideLookupErrorFallsThroughToGroup",
        "UserLevelFallbackWhenGroupUnlimited", "NoLimitsStillCounts", "RedisErrorFailOpen",
        "NoGroupUsesUserOnly", "NilUserIsNoop", "SnapshotConfirmedNoOverrideSkipsLookup",
        "SnapshotForAnotherGroupStillLooksUp", "OverrideFromAnotherGroupMustNotApply",
        "SnapshotOverrideAppliesForItsOwnGroup",
    )),
)
SUITES = {
    "r2-red": (REPOSITORY, R2_ROOTS),
    "r2-green": (REPOSITORY, R2_ROOTS),
    "r3-red": (SERVICE, (R3_OPAQUE, R3_USAGE, R3_CONTROL)),
    "r3-green": (SERVICE, R3_ROOTS),
    "contracts": (SERVICE, CONTRACT_ROOTS),
    "redis-green": (REPOSITORY, ("TestUserRPMClockRealRedisTransactionsAcrossInstances",)),
}
CONTAMINATION = re.compile(
    r"build failed|setup failed|undefined:|no tests to run|panic:|fatal error:|"
    r"warning: data race|race detected|test timed out|signal:|sigsegv|sigabrt|"
    r"out of memory|core dumped|cannot allocate memory", re.I,
)


def require(condition, message):
    if not condition:
        raise ValueError(message)


def validate(raw, stderr, status, suite):
    package, roots = SUITES[suite]
    events = [json.loads(line) for line in raw.splitlines() if line.strip()]
    require(events and all(isinstance(event, dict) for event in events), "missing JSON events")
    output = "".join(event.get("Output", "") for event in events) + stderr
    require(not CONTAMINATION.search(output), "compilation, runtime or infrastructure failure")
    require(not any(event.get("Action") in ("skip", "build-fail") for event in events),
            "skip or build failure is not acceptance evidence")
    runs = Counter()
    terminals = {}
    text = {}
    package_results = []
    for event in events:
        test, action = event.get("Test"), event.get("Action")
        if test:
            require(event.get("Package") == package, "unexpected test package")
            require(test.split("/", 1)[0] in roots, "unexpected selected test: " + test)
            text[test] = text.get(test, "") + event.get("Output", "")
            if action == "run":
                runs[test] += 1
            if action in ("pass", "fail"):
                require(test not in terminals, "duplicate test completion: " + test)
                terminals[test] = action
        elif action in ("pass", "fail"):
            require(event.get("Package") == package, "unexpected package result")
            package_results.append(action)
    require(set(runs) == set(terminals) == set(text), "tests did not all start and finish")
    require(all(count == 1 for count in runs.values()), "test execution repeated")
    require({test.split("/", 1)[0] for test in runs} == set(roots), "selected root missing")
    require(all(root in runs for root in roots), "selected parent root did not execute")
    require(len(package_results) == 1, "missing or repeated package result")
    failed = {test for test, action in terminals.items() if action == "fail"}

    def assertion(test, pattern):
        owned = text.get(test, "")
        require(re.search(r"Test:\s+" + re.escape(test) + r"\s*(?:\n|$)", owned),
                "missing assertion ownership: " + test)
        require(re.search(pattern, owned, re.S), "wrong behavioral assertion: " + test)

    if suite == "r2-red":
        require(status == 1 and package_results == ["fail"], "RED needs normal exit 1")
        require(failed == set(R2_ROOTS[:2]), "both R2 counterexamples must fail; control must pass")
        require(set(runs) == set(R2_ROOTS), "unexpected R2 subtests")
        assertion(R2_ROOTS[0], r"Not equal:.*(?:a warm instance must join|a sampled old minute|user bucket at|group bucket at)")
        assertion(R2_ROOTS[1], r'Expected error with "synthetic Redis TIME failure" in chain but got nil\.')
    elif suite == "r3-red":
        require(status == 1 and package_results == ["fail"], "RED needs normal exit 1")
        children = {
            R3_OPAQUE + "/ordinary": "pass",
            R3_OPAQUE + "/escaped_done": "fail",
            R3_OPAQUE + "/escaped_terminal": "fail",
            R3_OPAQUE + "/escaped_both": "fail",
            R3_USAGE + "/ordinary": "pass",
            R3_USAGE + "/escaped": "fail",
        }
        expected_failed = {R3_OPAQUE, R3_USAGE} | {name for name, action in children.items() if action == "fail"}
        require(failed == expected_failed, "unexpected R3 failure set or failed control")
        require(set(runs) == set(roots) | set(children), "missing named R3 subtest")
        for name, action in children.items():
            require(terminals[name] == action, "wrong subtest result: " + name)
        assertion(R3_OPAQUE + "/escaped_done", r"Error:.*should have 1 item.*opaque done item must survive the empty terminal output")
        for name in (R3_USAGE + "/escaped", R3_OPAQUE + "/escaped_terminal", R3_OPAQUE + "/escaped_both"):
            assertion(name, r"Not equal:\s+expected:\s+11\s+actual\s*:\s+0")
    else:
        require(status == 0 and package_results == ["pass"] and not failed, "candidate GREEN failed")
        require(all(terminals[root] == "pass" for root in roots), "candidate root did not pass")
        if suite == "r3-green":
            for name in (R3_OPAQUE + "/escaped_done", R3_OPAQUE + "/escaped_terminal",
                         R3_OPAQUE + "/escaped_both", R3_USAGE + "/escaped",
                         R3_OPAQUE + "/ordinary", R3_USAGE + "/ordinary"):
                require(terminals.get(name) == "pass", "candidate named control/counterexample missing: " + name)
    return {"suite": suite, "exit_code": status, "roots": list(roots),
            "passed_tests": sum(action == "pass" for action in terminals.values()),
            "failed_tests": sorted(failed), "accepted": True}
