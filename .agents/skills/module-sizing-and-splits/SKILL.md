---
name: module-sizing-and-splits
description: >-
  Use before creating new source files, growing files past 300 lines, splitting
  large modules or test suites, or modifying >500-LOC legacy god-files. Applies
  a 4-stage progressive LOC ratchet (Green sweet spot & >=100-LOC anti-classitis
  floor, Amber watch zone, Red split ceiling, and Legacy freeze/hotspot ratchet).
  Defer internal API design to software-design-philosophy and local cleanup to
  code-simplification.
license: MIT
---

# Progressive Module Sizing, Split Seams & Legacy Ratchet

Govern file size as a **progressive 4-stage gradient** (never a rigid cliff or big-bang rewrite), balancing Ousterhout module depth (`Hidden Logic / Interface Cost`) against Divergent Change and single-read agent ergonomics (`800`-line read window, unique edit targets, 1-file-per-worker parallel ownership).

## Language & Role Threshold Matrix (LOC)

| Role / Language | 1. Green (Sweet Spot) | 2. Amber (Watch Zone) | 3. Red (Hard Split Ceiling) |
| :--- | :---: | :---: | :---: |
| Go business logic (`*.go`, non-test) | 120 – 300 | 300 – 400 | 500 |
| TypeScript / JS domain (`*.ts`, `*.js`) | 100 – 280 | 280 – 360 | 450 |
| Vue / React UI (`*.vue`, `*.tsx`, `*.jsx`) | 80 – 220 | 220 – 280 | 350 |
| Python business logic (`*.py`, non-test) | 80 – 250 | 250 – 320 | 400 |
| Rust business logic (`*.rs`, non-test) | 120 – 320 | 320 – 420 | 550 |
| Behavioral / table-driven tests (`*_test.*`, `*.spec.*`, `*.test.*`) | 150 – 350 | 350 – 450 | 600 |

**Exemptions (never count or split)**: Generated code (`backend/ent/**` outside `ent/schema/**`, `wire_gen.go`, `*.pb.go`, `*_gen.*`, OpenAPI/GraphQL/Prisma/SQLC), lockfiles, vendored `third_party/**`, immutable DB migrations (`backend/migrations/**`), and declarative static schema/pricing/fixture tables.

## 4-Stage Progressive Governance Gradient

1. **Stage 1 — Green (Cohesive Sweet Spot & Anti-Classitis Floor)**: Keep one cohesive domain concept in one file. Enforce a `>= 100–120 LOC` floor for non-trivial modules (`30–55 LOC` per file is fixed import/type overhead) — do not shatter a cohesive `250-LOC` module into shallow `50-LOC` pass-through files (`< 100 LOC` is valid only for isolated boundary adapters or standalone entrypoints).
2. **Stage 2 — Amber (Organic Growth / Watch Zone)**: Allow single-concept organic growth without forced splitting. Stop accreting unrelated responsibilities and note candidate information-hiding seams before further expansion.
3. **Stage 3 — Red (Hard Split Ceiling for New & Growing Files)**: Keep every file safely inside the `800`-line single-read window. Before crossing Red, extract a distinct decision behind `1–3` narrow entry points using zero-export package siblings (and compress repetitive tests into table-driven matrices before splitting test files). Never split mid-algorithm or into temporal `part1`/`part2` phases.
4. **Stage 4 — Legacy Ratchet (Progressive Convergence for Existing `> Ceiling`, `500`–`3,500+` LOC God-Files)**:
   - **Step A — Freeze / Zero-Bloat Sprout on `fix`/`feat` PRs**: Never run big-bang decomposition inside a bugfix or feature PR. Put `100%` of new business logic in a cohesive sibling module (`120–250 LOC`) and touch the legacy god-file only via `1–4 LOC` call-site hooks (`<= 10–15` net lines; strictly monotonic ratchet).
   - **Step B — Hotspot-Driven Incremental `refactor` PRs**: Decompose pre-existing god-file code only when active churn exposes friction — extract **one cohesive subdomain (`150–300 LOC`) per standalone zero-behavior-change `refactor` PR**, leaving cold, stable legacy files undisturbed.

## Progressive Reference — Load Only When Needed

- Read [references/progressive-ratchet-and-seams.md](./references/progressive-ratchet-and-seams.md) **only** when executing a split on a `> 400 LOC` file or planning a legacy god-file extraction.

## Self-Verification Gate

- `wc -l` on touched non-exempt files: new/split files land in Green/Amber (`< Red` ceiling, `< 800`-line read window) and clear the `>= 100–120 LOC` anti-classitis floor.
- `git diff --stat`: any `fix`/`feat` PR touching an existing `> Ceiling` god-file adds `<= 10–15` net hook lines (zero inline domain bloat); structural extractions ship in standalone zero-behavior-change `refactor` PRs.
- Seam depth: every extracted file hides a complete subdomain invariant behind `1–3` narrow entry points with zero temporal `part1`/`part2` shards or shallow pass-through wrappers.
