---
name: code-simplification
description: >-
  Use when cleaning up, simplifying, or refactoring working code within a
  function or module to reduce accidental complexity without changing
  observable behavior. Eliminates deep nesting, dead flags, redundant
  wrappers, and speculative generality. Defer cross-module API design to
  software-design-philosophy, file-level splits to module-sizing-and-splits,
  and commit or PR packaging to git-workflow-and-versioning.
license: MIT
metadata:
  upstream: https://github.com/addyosmani/agent-skills/tree/main/skills/code-simplification
---

# Code Simplification (Behavior-Preserving Intra-Module Cleanup)

Reduce comprehension cost inside working functions and modules while keeping observable behavior 100% invariant. Optimize for reader clarity and direct control flow, not minimum line count.

## Simplification Invariants & Stop Rules

1. **Exact Behavioral Invariance**:
   - Inputs, outputs, error types/codes, side-effect ordering, and boundary cases must remain identical.
   - If a cleanup breaks an existing behavioral test or requires rewriting test expectations to pass, it altered behavior — revert and isolate why.
2. **Chesterton's Fence Before Removal**:
   - Trace callers, callees, tests, and `git log -S` / `git blame` before deleting an unfamiliar guard, clamp, retry, or fallback. Delete dead or defensive residue only after verifying the constraint no longer applies.
3. **High-Signal Targets**:
   - **Control flow**: Flatten `3+` levels of nesting via early-return guard clauses; replace nested ternaries and dense accumulator chains with explicit branches or lookup maps.
   - **Indirection & dead weight**: Remove single-implementation strategy/factory wrappers, pure pass-through delegators, unused boolean mode flags, unreachable branches, and redundant type casts.
   - **Naming & comments**: Rename generic identifiers (`data`, `res`, `tmp`, `val`, `flag`) to domain-accurate nouns/predicates; delete comments that restate *what* the code does while preserving comments that record *why*, invariants, or external quirks.
   - **Duplication**: Consolidate repeated multi-line domain checks that change for the same reason, while leaving coincidental 2-line structural similarities decoupled.
4. **Anti-Over-Simplification Stop Rules**:
   - **No shallow micro-helper fragmentation**: Do not slice a linear 35-line sequence into five 7-line helpers that scatter local variables across the file. Extract an internal helper only when its name + signature removes the need to read its body.
   - **No line-golfing or hot-path regressions**: Keep a clear 5-line `if/else` over a dense 1-liner, and never trade away measured hot-path allocation or algorithmic efficiency for syntactic brevity.
5. **Codebase Consistency & Surgical Scope**:
   - Match neighboring conventions (`AGENTS.md`, error-wrapping idioms, import layout, type annotations).
   - Restrict simplification strictly to code touched by the task (or an explicit refactor scope) — never mix drive-by cleanups of unrelated files into a bugfix or feature diff. For mechanical transforms spanning `> 500 LOC`, use deterministic AST/codemod scripts rather than hand edits.

## Self-Verification Gate

- Existing behavioral tests pass unmodified (`0` expectation changes required).
- Build, typechecker, and repository linter succeed with `0` new warnings and `0` weakened error paths.
- `git diff` confirms lower nesting/indirection strictly within target scope, zero unused imports or orphaned helpers, and zero unrelated file churn.
