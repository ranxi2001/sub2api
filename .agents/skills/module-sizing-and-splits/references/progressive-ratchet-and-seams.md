# Progressive Ratchet Mechanics & Language-Specific Deep Seams

Load this reference when splitting a file approaching or exceeding its **Red Split Ceiling** (`> 400 LOC` backend / `> 280 LOC` UI / `> 450 LOC` tests) or planning an extraction from an existing **Stage 4 Legacy God-File**.

## 1. Language-Specific Deep-Seam Extraction Patterns

### Go — Same-Package Unexported Sibling Extraction
- **Zero-Export Cost**: Extract a cohesive subdomain (e.g., stream completeness policy, retry/backoff state machine, request signer, or SQL filter compiler) into `<domain>_<seam>.go` inside the **same Go package**.
- **Keep Internals Unexported**: Keep helper functions, intermediate structs, and error classifiers package-private (`lowerCamelCase`) so external package callers observe zero API expansion.
- **Narrow Data Coupling**: Pass only the `1–3` required value inputs to pure functions or a focused sub-struct rather than hanging 40 methods across 6 files off an 18-field God-Service receiver:
  ```go
  // Legacy god-file hook (1-3 LOC call site):
  verdict, err := evaluateStreamCompleteness(respMeta, chunkStats)
  ```

### Vue / React — Composable / Hook + Pure Domain Service Extraction
- **View Layer (`80–200 LOC` in `.vue` / `.tsx`)**: Keep template/JSX markup, accessibility attributes, and direct DOM event bindings in the component.
- **Stateful Orchestration (`100–220 LOC` in `use<Feature>.ts`)**: Extract reactive lifecycle, async request coordination, pagination/filter state, and optimistic rollback into a composable or custom hook returning a narrow `{ state, actions }` contract.
- **Pure Domain Policy (`100–220 LOC` in `<feature>Policy.ts`)**: Extract framework-free business calculations, payload normalization, validation matrices, and formatting into plain TypeScript functions unit-testable without DOM mounting:
  ```ts
  // View (.vue/.tsx) -> useQuotaEditor.ts (state/async) -> quotaPolicy.ts (pure rules)
  export function clampQuotaWindow(raw: QuotaDraft, limits: TierLimits): NormalizedQuota
  ```
- **No Component Confetti**: Never shatter one cohesive form or table into eight `< 40 LOC` prop-drilled wrapper components forwarding the same 10 props down three layers.

### TypeScript / Python — Internal Sub-Module Behind Package Facade
- **Stable Entry Facade**: Keep the existing public module (`index.ts` / `<service>.ts` or `__init__.py` / `<service>.py`) as the caller-facing facade exporting only `1–3` high-level operations.
- **Private Sibling Sub-Modules**: Place extracted invariants in private sibling modules (`_quota_window.py`, `internal/streamFraming.ts`, `internal/tokenBudget.ts`) without re-exporting internal scratch DTOs, regexes, or mutable caches.
- **Cycle Test**: If the facade and extracted sub-module need circular imports or mutate a shared dictionary/map, the split cut across a single invariant — merge the shared representation back into one owning module.

### Rust — Module Sub-Files with `pub(crate)` / Private Visibility
- **Cohesive Type + Invariant Locality**: Keep a struct, its error enum, and invariant-enforcing `impl` blocks together (`120–320 LOC`).
- **Private Sub-Module Split**: When crossing `420–550 LOC`, move orthogonal protocol codecs or policy evaluators into private child modules (`mod framing;`) exposing `1–3` `pub(super)` or `pub(crate)` entry points, and move `#[cfg(test)]` suites `> 150 LOC` into sibling test files.

### Test Suites — Table-Driven Matrix Compression Before File Split
- **Compress First**: Before splitting a `450–600 LOC` test file, collapse repetitive `30–50 LOC` procedural tests exercising the same public seam into a table-driven matrix (`[]struct{ name, in, want, wantErr }`, `test.each`, or `@pytest.mark.parametrize`) with shared fixture builders.
- **High-Signal Case Rows**: Cover nominal inputs, exact boundaries (`N-1`, `N`, `N+1`, zero/empty), and refusal/malformed error paths — routinely shrinking `550 LOC` to `180–240 LOC` with stronger coverage:
  ```go
  cases := []struct {
      name    string
      in      StreamInput
      want    CompletenessVerdict
      wantErr error
  }{ /* nominal, exact boundary N-1/N/N+1, malformed/truncated */ }
  ```
- **Seam-Aligned Splits Only**: Split into `<module>_<seam>_test.*` only when separating distinct behavioral contracts or isolating slow integration fixtures from fast unit suites.

## 2. Split Anti-Patterns (Reject on Sight)

| Anti-Pattern | Failure Symptom | Deep-Module Correction |
| :--- | :--- | :--- |
| **Temporal `step1` / `step2` Splits** (`parse` -> `transform` -> `serialize`) | Wire-format or schema changes force lockstep edits across all 3 files (change amplification + back-door leakage). | Group by **owned knowledge/invariant**: one module encapsulates both parsing and serialization of a format. |
| **Shallow Pass-Through Shards (`< 100 LOC`)** (`types`, `constants`, `helpers`, `validators`, `mappers`) | `30–55 LOC` per-file import/type boilerplate yields ~50% overhead and forces private fields public across files. | Keep types, constants, and validation inside the `120–300 LOC` module enforcing their invariants. |
| **Leaking Struct Internals Across Packages** | Exporting private struct fields, mutexes, or raw DB handles just so a new child package can mutate them. | Split **within the same package** first; extract a sub-package only when it owns independent state behind a narrow API. |
| **Mid-Algorithm Line-Counter Slicing** (`engine_part1.go`, `engine_part2.go`) | Slices an irreducible state machine, parser loop, or saga mid-abstraction, obscuring local control flow. | Keep an irreducible `500+ LOC` single algorithm whole and document why no internal seam exists. |

## 3. Legacy God-File Hotspot Ratchet Playbook (`> Ceiling`, `500`–`3,500+` LOC)

### Step A — Monotonic Freeze & Sibling Sprout (During `fix` / `feat` PRs)
1. **Zero Big-Bang Rewrites in Behavioral PRs**: Never mix structural decomposition of pre-existing god-file methods into a bugfix or feature branch.
2. **Sprout Cohesive Sibling (`120–250 LOC`)**: Implement `100%` of new domain structs, policy tables, parsers, defaults, bounds clamping, and error mapping in a new sibling file + table-driven `<sibling>_test` (`150–300 LOC`).
3. **Surgical Call-Site Hook (`<= 10–15` Net Lines Total)**: Delegate from the legacy god-file via `1–4 LOC` call-site hooks:
   - Legacy file net growth stays `<= 10–15 LOC` (strictly monotonic freeze).
   - Pull defaults, normalization, and error wrapping downward into the new sibling so the legacy call site stays minimal.

### Step B — Hotspot-Driven Standalone `refactor` PR Checklist
1. **Triage by Active Churn x Friction**: Prioritize god-files with recurring `git log` churn, merge conflicts, or bug clusters. Leave cold, stable legacy files undisturbed.
2. **Pin Public-Seam Behavior First**: Confirm characterization/behavioral tests cover the target subdomain via existing public entry points before moving production lines (add pinch-point tests first if uncovered).
3. **Extract Exactly One Subdomain per PR (`150–300 LOC`)**: Carve out one cohesive responsibility (e.g., webhook signature verification, quota reconciliation, or SSE stream framing) per `refactor` PR — never shatter `3,000 LOC` into 12 files in one unreviewable PR.
4. **Guarantee Zero Behavioral Drift**:
   - Keep external signatures, error codes, metrics, and log contracts `100%` identical.
   - Run pre-existing behavioral tests **unmodified** (`0` feature or bugfix changes mixed into the `refactor` diff).
5. **Verify Monotonic Ratchet Metrics**:
   - Legacy god-file drops strictly by `150–300 LOC`.
   - Extracted sibling lands in the Green sweet spot (`120–300 LOC`) behind `1–3` narrow entry points.
   - Fresh build, linter, typecheck, and race-enabled test suites exit `0`.
