---
name: software-design-philosophy
description: >-
  Use when designing or reviewing module boundaries, package or class APIs,
  abstractions, or deciding whether to extract, merge, or layer functions and
  types. Applies John Ousterhout's deep-module principles: simple interfaces
  hiding rich functionality, information hiding, and pulling complexity
  downward. Defer physical file LOC thresholds and legacy god-file splits to
  module-sizing-and-splits, and intra-function cleanup to code-simplification.
license: MIT
metadata:
  upstream: https://github.com/wondelai/skills/tree/main/software-design-philosophy
---

# Software Design Philosophy (Deep Modules & Complexity Control)

Evaluate every structural decision by whether it reduces system-wide complexity — minimizing dependencies (change amplification) and obscurity (cognitive load and unknown unknowns) rather than optimizing for small method or class counts.

## Architectural Invariants & Decision Rules

1. **Maximize Module Depth (`Hidden Functionality / Interface Cost`)**:
   - A module's interface (signatures, parameters, call-ordering rules, config knobs, exported error modes) is the complexity cost imposed on every caller; its hidden implementation is the benefit.
   - Extract a function, class, or package only when its interface is materially simpler than its body. Merge shallow pass-through methods, thin wrappers, and fragmented micro-classes ("classitis") that add boundaries without hiding decisions.
2. **Design Interfaces Twice (Caller-First)**:
   - Before committing to a non-trivial boundary, sketch at least two genuinely distinct interface shapes from the caller's perspective. Pick the shape where callers state intent in domain terms while knowing the fewest internal details.
3. **Organize by Knowledge, Not Temporal Order (Information Hiding)**:
   - Encapsulate each data format, protocol, invariant, or policy choice inside a single module. Never split modules purely by execution order (`parse` → `process` → `serialize`) when stages share representation assumptions.
   - Treat lockstep edits across two modules (back-door or interface leakage) as a design defect: consolidate the shared knowledge into one owning module.
4. **Pull Complexity Downward & Define Errors Out of Existence**:
   - Absorb sensible defaults, bounds clamping, normalization, and retry/edge-case mechanics inside the module instead of exporting configuration parameters or recoverable exceptions to every caller.
   - Keep parameters strictly for facts only the caller possesses. Choose boundary semantics that handle benign edge cases naturally (e.g., idempotent delete, clamped slice range), surfacing errors only when callers must take distinct recovery action.
5. **Somewhat General-Purpose Interfaces, Current-Needs Implementations**:
   - Ask: *"What is the simplest interface that covers all current uses?"* Prefer one clean general operation over proliferating special-case methods, without adding speculative hooks for hypothetical future features.
6. **Interface Comments Capture Unstated Contracts**:
   - Write doc comments for abstractions, units, invariants, ownership/concurrency rules, boundary behavior, and *why* a non-obvious design was chosen — never restate *what* the code or signature already says. If an interface comment cannot be stated simply, simplify the abstraction first.
7. **Strategic Structure Investment**:
   - Avoid tactical boolean-flag shortcuts that accrete special cases across callers; invest modest structural cleanup alongside feature work when an interface seam is genuinely strained (while keeping large legacy reorganizations in dedicated `refactor` PRs).

## Self-Verification Gate

- Every newly introduced type, package, or helper hides non-trivial logic or an invariant behind a narrower interface than its implementation (zero pure pass-through delegators).
- Changing the internal data structure, threshold table, or wire parsing inside the module requires `0` caller signature or call-site edits.
- Call sites do not repeat identical pre-call clamping, flag combinations, or post-call error filtering that belongs inside the module.
- Exported/module entry points carry concise interface comments documenting contracts, invariants, and edge semantics without restating code mechanics.
