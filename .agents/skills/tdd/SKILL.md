---
name: tdd
description: >-
  Use when writing unit or integration tests, implementing features test-first,
  reproducing bugs before fixing them, pinning legacy behavior before
  refactoring, or compressing repetitive test files into table-driven suites.
  Enforces public-seam behavioral testing, boundary-only mocking, and
  anti-tautology checks. Defer production module boundaries to
  software-design-philosophy and test-file LOC limits to
  module-sizing-and-splits.
license: MIT
metadata:
  upstream: https://github.com/mattpocock/skills/tree/main/skills/engineering/tdd
---

# Behavioral & Table-Driven Test Design (TDD)

Write tests that verify observable contracts at module seams and survive internal refactors unchanged.

## Core Testing Invariants

1. **Test Observable Behavior at Public Seams**:
   - Exercise capabilities strictly through the module's public or package interface (`software-design-philosophy`), asserting returned values, error contracts, and externally visible state transitions — never private helpers, call counts, or side-channel DB/struct inspection.
   - Respect project domain vocabulary (`GLOSSARY.md`, `AGENTS.md`). Ask the user to confirm test seams only when the external contract itself is ambiguous.
2. **Red-Green Vertical Slices & Bug Reproduction**:
   - **Bug fixes**: Write a focused test reproducing the exact failure first, confirm it fails for the expected reason, then apply the minimal production fix to turn it green.
   - **Features**: Progress one vertical tracer slice at a time (one behavioral test → minimal passing implementation → repeat) rather than bulk-writing horizontal speculative test suites up front.
   - **Untested legacy code**: Before structural refactoring, pin current observable behavior at the nearest clean pinch-point seam with characterization tests.
3. **Eliminate Tautologies, Internal Mocks & Mock Drift**:
   - **No tautologies**: Expected values must come from independent literals, worked spec examples, or golden fixtures — never recompute the production formula inside the test assertion.
   - **Mock external system boundaries only**: Never mock internal collaborators or modules you own. Inject fakes/stubs strictly at external I/O boundaries (third-party HTTP/RPC/SSE, wall clock, randomness, external processes), deriving fake responses and error shapes from verified upstream schemas or recorded payloads so mocks cannot drift from reality.
4. **Compact Table-Driven Boundary Matrices (`150–350 LOC` target, `<= 600 LOC` ceiling)**:
   - Consolidate tests sharing the same seam and setup into clean table-driven subtests rather than copy-pasting 50-line procedural blocks.
   - Cover each seam across three high-signal row classes: (a) nominal valid inputs, (b) exact boundaries (`0`, empty, `max-1`, `max`, `max+1`, type/int64 overflow clamps, nested/malformed edge tokens), and (c) error, timeout, truncation, or refusal paths — plus explicit negative-isolation rows proving untouched modes experience `0` side effects.
5. **Repo-Native Runner & Race Verification**:
   - Discover and execute the repository's native test runner, build tags, and concurrency/race flags (e.g., `go test -race -tags=unit`, `vitest run`) rather than assuming generic defaults, confirming output never silently says `no tests to run`.

## Self-Verification Gate

- Every new test fails when the guarded production behavior or fix is reverted (proving non-tautological sensitivity).
- Zero internal/domain collaborators are mocked; any external boundary stub matches documented real-world payload/error shapes.
- Test files avoid copy-pasted procedural scaffolding via table-driven subtests and stay within `<= 600 LOC` (`< 800`-line single-read window).
- Full affected test suite passes fresh (including race detector and required build tags where supported).
