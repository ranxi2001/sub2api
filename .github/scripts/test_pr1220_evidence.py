"""Synthetic oracle guards only; the workflow runs these before real Go evidence."""
import copy
import json
import unittest

from pr1220_evidence import R2_ROOTS, R3_CONTROL, R3_OPAQUE, R3_USAGE, SUITES, validate


def event(package, action, test=None, output=None):
    row = {"Package": package, "Action": action}
    if test is not None:
        row["Test"] = test
    if output is not None:
        row["Output"] = output
    return row


def evidence(suite):
    package, roots = SUITES[suite]
    failures = {}
    children = {}
    red = suite.endswith("-red")
    if suite == "r2-red":
        failures = {
            R2_ROOTS[0]: "Not equal:\nexpected: 1\nactual  : 2\nMessages: a sampled old minute is charged once, not reused for later calls",
            R2_ROOTS[1]: 'Expected error with "synthetic Redis TIME failure" in chain but got nil.',
        }
    if suite in ("r3-red", "r3-green"):
        children = {
            R3_OPAQUE: ["ordinary", "escaped_done", "escaped_terminal", "escaped_both"],
            R3_USAGE: ["ordinary", "escaped"],
        }
        if red:
            failures = {
                R3_OPAQUE + "/escaped_done": "Error: [] should have 1 item(s), but has 0\nMessages: opaque done item must survive the empty terminal output",
                R3_OPAQUE + "/escaped_terminal": "Not equal:\nexpected: 11\nactual  : 0",
                R3_OPAQUE + "/escaped_both": "Not equal:\nexpected: 11\nactual  : 0",
                R3_USAGE + "/escaped": "Not equal:\nexpected: 11\nactual  : 0",
            }
    rows = [event(package, "start")]
    for root in roots:
        rows.append(event(package, "run", root))
        for suffix in children.get(root, []):
            name = root + "/" + suffix
            rows.append(event(package, "run", name))
            if name in failures:
                rows.append(event(package, "output", name, failures[name] + "\nTest: " + name + "\n"))
            rows.append(event(package, "fail" if name in failures else "pass", name))
        if root in failures:
            rows.append(event(package, "output", root, failures[root] + "\nTest: " + root + "\n"))
        root_failed = root in failures or any(name.startswith(root + "/") for name in failures)
        rows.append(event(package, "fail" if root_failed else "pass", root))
    rows.append(event(package, "fail" if red else "pass"))
    return rows


def check(rows, suite, status=None, stderr=""):
    if status is None:
        status = 1 if suite.endswith("-red") else 0
    return validate("\n".join(json.dumps(row) for row in rows) + "\n", stderr, status, suite)


class PR1220EvidenceTests(unittest.TestCase):
    def test_accepts_completed_behavioral_red_and_all_clean_green_suites(self):
        for suite in SUITES:
            with self.subTest(suite=suite):
                self.assertTrue(check(evidence(suite), suite)["accepted"])

    def test_rejects_wrong_exit_missing_root_and_missing_package_result(self):
        for suite in SUITES:
            rows = evidence(suite)
            mutations = {
                "wrong exit": (rows, 0 if suite.endswith("-red") else 1),
                "missing root": ([row for row in rows if row.get("Test") != SUITES[suite][1][0]], None),
                "missing package": (rows[:-1], None),
            }
            for name, (changed, status) in mutations.items():
                with self.subTest(suite=suite, mutation=name), self.assertRaises(ValueError):
                    check(changed, suite, status)

    def test_r3_green_rejects_both_missing_escaped_terminal_leaves(self):
        missing = {R3_OPAQUE + "/escaped_terminal", R3_OPAQUE + "/escaped_both"}
        rows = [row for row in evidence("r3-green") if row.get("Test") not in missing]
        with self.assertRaisesRegex(ValueError, "candidate named control/counterexample missing"):
            check(rows, "r3-green")

    def test_r3_green_rejects_each_missing_named_leaf(self):
        for name in (R3_OPAQUE + "/ordinary", R3_OPAQUE + "/escaped_done",
                     R3_OPAQUE + "/escaped_terminal", R3_OPAQUE + "/escaped_both",
                     R3_USAGE + "/ordinary", R3_USAGE + "/escaped"):
            rows = [row for row in evidence("r3-green") if row.get("Test") != name]
            with self.subTest(test=name), self.assertRaisesRegex(
                    ValueError, "candidate named control/counterexample missing"):
                check(rows, "r3-green")

    def test_r3_green_rejects_failed_or_skipped_leaves_roots_and_package(self):
        for action in ("fail", "skip"):
            rows = evidence("r3-green")
            for index, row in enumerate(rows):
                if row["Action"] != "pass":
                    continue
                changed = copy.deepcopy(rows)
                changed[index]["Action"] = action
                with self.subTest(test=row.get("Test"), action=action), self.assertRaises(ValueError):
                    check(changed, "r3-green")

    def test_rejects_skips_incomplete_duplicate_and_unexpected_events(self):
        rows = evidence("r3-red")
        for mutation in ("skip", "unfinished", "duplicate", "unexpected package", "unexpected test"):
            changed = copy.deepcopy(rows)
            target = next(row for row in changed if row.get("Test") == R3_USAGE + "/escaped" and row["Action"] == "fail")
            if mutation == "skip":
                target["Action"] = "skip"
            elif mutation == "unfinished":
                changed.remove(target)
            elif mutation == "duplicate":
                changed.append(copy.deepcopy(target))
            elif mutation == "unexpected package":
                target["Package"] = "unrelated/package"
            else:
                target["Test"] = "TestUnrelated"
            with self.subTest(mutation=mutation), self.assertRaises(ValueError):
                check(changed, "r3-red")

    def test_rejects_wrong_behavior_and_assertion_ownership(self):
        for suite in ("r2-red", "r3-red"):
            for mutation in ("wrong assertion", "wrong owner", "assertion moved to package"):
                changed = evidence(suite)
                target = next(row for row in changed if row["Action"] == "output")
                if mutation == "wrong assertion":
                    target["Output"] = "Error: unrelated assertion\nTest: " + target["Test"] + "\n"
                elif mutation == "wrong owner":
                    target["Output"] = target["Output"].replace("Test: " + target["Test"], "Test: TestOther")
                else:
                    del target["Test"]
                with self.subTest(suite=suite, mutation=mutation), self.assertRaises(ValueError):
                    check(changed, suite)

    def test_rejects_passing_counterexample_or_failing_control(self):
        for suite, test, action in (
            ("r2-red", R2_ROOTS[0], "pass"),
            ("r2-red", R2_ROOTS[2], "fail"),
            ("r3-red", R3_OPAQUE + "/escaped_done", "pass"),
            ("r3-red", R3_CONTROL, "fail"),
            ("r3-red", R3_USAGE + "/ordinary", "fail"),
        ):
            changed = evidence(suite)
            terminal = next(row for row in changed if row.get("Test") == test and row["Action"] in ("pass", "fail"))
            terminal["Action"] = action
            with self.subTest(suite=suite, test=test), self.assertRaises(ValueError):
                check(changed, suite)

    def test_rejects_compilation_setup_runtime_and_race_contamination(self):
        for message in ("build failed", "setup failed", "undefined: missing", "no tests to run",
                        "panic: synthetic", "fatal error: synthetic", "WARNING: DATA RACE",
                        "race detected", "test timed out", "signal: killed", "out of memory"):
            with self.subTest(message=message), self.assertRaises(ValueError):
                check(evidence("r2-red"), "r2-red", stderr=message)

    def test_rejects_malformed_or_empty_json(self):
        for raw in ("", "not JSON", "[]", "null"):
            with self.subTest(raw=raw), self.assertRaises((ValueError, TypeError)):
                validate(raw, "", 0, "redis-green")

    def test_real_redis_exit_zero_without_named_execution_is_not_green(self):
        package, _ = SUITES["redis-green"]
        with self.assertRaises(ValueError):
            check([event(package, "start"), event(package, "pass")], "redis-green")

    def test_r2_unrelated_redis_error_is_not_the_cached_clock_counterexample(self):
        rows = evidence("r2-red")
        target = next(row for row in rows if row.get("Test") == R2_ROOTS[1] and row["Action"] == "output")
        target["Output"] = 'Target error should be in err chain:\nexpected: "synthetic Redis TIME failure"\nin chain: "wrong error"\nTest: ' + R2_ROOTS[1] + "\n"
        with self.assertRaises(ValueError):
            check(rows, "r2-red")


if __name__ == "__main__":
    unittest.main()
