---
name: git-workflow-and-versioning
description: >-
  Use when staging changes, crafting commits, splitting mixed working-tree
  diffs, running pre-push verification and OPSEC checks, authoring or updating
  Pull Requests, or tagging releases. Enforces single-concern atomic commits,
  strict separation of structural refactors from bugfix or feature PRs,
  minimal PR diff budgets, and fresh execution-backed verification evidence.
license: MIT
metadata:
  upstream: https://github.com/addyosmani/agent-skills/tree/main/skills/git-workflow-and-versioning
---

# Git Workflow, Atomic PRs & Versioning Discipline

Keep version history bisectable, reviewable, and reversible through single-concern commits, minimal-diff PRs, and fresh pre-push verification.

## Core Commit & PR Invariants

1. **One Logical Concern Per Commit & PR (Never Mix Refactoring With Bugfix/Feature PRs)**:
   - Each commit must represent one self-contained, buildable, test-passing logical change.
   - **Strict refactor vs. behavior split**: Never bundle structural decomposition, legacy god-file splitting, or broad formatting/style cleanup of pre-existing code into a `fix` or `feat` PR. Ship structural reorganization of existing modules as an independent, zero-behavior-change `refactor` branch/PR so reviewers and `git bisect` / `git revert` can evaluate behavior changes and structural moves independently.
   - Follow repository commit conventions (`<type>(<scope>): <imperative summary>` with `feat|fix|refactor|test|docs|chore`, plus a concise body stating *why*, root cause, and non-obvious invariants rather than restating the diff).
2. **PR Diff Budget & Scope Containment**:
   - Aim for `100–350 LOC` net PR diffs. Treat `> 500 LOC` diffs as a mandatory audit trigger: check for inline god-file accretion (`module-sizing-and-splits`) or repetitive procedural test bloat (`tdd`), and split orthogonal concerns before opening/updating a PR.
   - Revert drive-by edits to unrelated files and ensure `.gitignore` / working tree excludes build artifacts, local IDE state, and scratch files.
3. **Strict Pre-Commit / Pre-Push OPSEC & Hygiene Audit**:
   - Use deterministic non-interactive CLI flags (`git --no-pager status --porcelain=v1`, `git diff --check`, `git diff --numstat`, `gh ... --json`).
   - Audit `git log -p <base>..HEAD` across code, tests, fixtures, comments, commit metadata, and PR text to confirm **zero** secrets/tokens, `.env` or `config.yaml` files, OAuth tickets/states, private domains, real server IPs, internal account/group identifiers, or leftover debug output.
   - Never force-push shared/protected branches; use `--force-with-lease` only on dedicated feature branches when explicitly updating a clean history.
4. **Fresh Execution Evidence Gate**:
   - Never claim build, lint, or tests pass from prior turns or static inspection. Execute the repository's affected build (including CI target OS/arch such as `GOOS=linux` when applicable), linter, typechecker, and test suites **fresh** on the final committed tree and confirm exit code `0`.
5. **High-Signal PR Description Structure**:
   - Honor `.github/PULL_REQUEST_TEMPLATE.md` and `CONTRIBUTING.md` first (including mandatory Agent usage disclosure and admin `NewFeatureBadge` checklist); ensure the PR body clearly communicates:
     - **Problem & Architecture**: Root cause and concise structural summary (module seam / call flow) showing how complexity stays encapsulated.
     - **Behavioral Scope & Untouched Blast Radius**: Exact conditions affected vs. sibling flows/callers verified invariant (`0` unintended side effects), plus compatibility/rollback boundaries.
     - **Verification Evidence**: Exact build, lint, and test commands executed with real pass/skip/not-run status.
6. **Semantic Versioning & Releases**:
   - Classify `MAJOR.MINOR.PATCH` by observable consumer impact (Hyrum's Law), derive versions from annotated tags (`vX.Y.Z`), and note migration/rollback constraints explicitly.

## Self-Verification Gate

- `git status --porcelain=v1` is completely clean and `git diff --check <base>...HEAD` reports `0` whitespace or conflict-marker errors.
- Commit history on `<base>..HEAD` contains only single-concern commits with zero mixed structural-refactor + bugfix/feature churn.
- Full OPSEC grep over `git log -p <base>..HEAD` and PR title/body returns `0` credentials, private domains, internal IPs, or internal identifiers.
- Fresh build, lint, typecheck, and test commands exited `0` on the exact HEAD SHA being pushed or reviewed.
