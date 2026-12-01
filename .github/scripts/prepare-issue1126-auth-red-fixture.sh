#!/usr/bin/env bash
# Historical RED only. Preserve the exact candidate fixture in evidence instead
# of compiling it against a production API that its baseline never provided.
set -euo pipefail
tree=$(cd "${2:-.}" && pwd)
baseline=$(git -C "$tree" rev-parse "$1^{commit}")
candidate=$(git -C "$tree" rev-parse "${3:-HEAD}^{commit}")
contract=backend/internal/repository/account_repo.go
fixture=backend/internal/repository/account_repo_issue1126_integration_test.go
if ! git -C "$tree" cat-file -e "$candidate:$fixture" 2>/dev/null; then exit 0; fi
if git -C "$tree" grep -q 'func (r \*accountRepository) UpdateOpenAIOAuthCredentialsIfUnchanged' "$baseline" -- backend/internal/repository; then exit 0; fi
if git -C "$tree" cat-file -e "$baseline:$fixture" 2>/dev/null; then
  printf 'refusing to isolate a baseline fixture: %s\n' "$fixture" >&2
  exit 1
fi
expected_contract=$(git -C "$tree" rev-parse "$baseline:$contract")
actual_contract=$(git -C "$tree" hash-object "$contract")
test "$actual_contract" = "$expected_contract"
expected_fixture=$(git -C "$tree" rev-parse "$candidate:$fixture")
test ! -L "$tree/$fixture"
evidence="${4:-$tree/evidence}"
mkdir -p "$evidence/issue1126-isolated-fixture"
archive="$evidence/issue1126-isolated-fixture/account_repo_issue1126_integration_test.go.txt"
if ! test -e "$tree/$fixture"; then
  test -f "$archive"
  test "$(git hash-object "$archive")" = "$expected_fixture"
  test "$(git -C "$tree" diff --name-only --diff-filter=D "$candidate" -- "$fixture")" = "$fixture"
  printf 'already-isolated baseline=%s candidate=%s path=%s baseline_fixture=absent candidate_blob=%s contract_blob=%s archive=%s\n' "$baseline" "$candidate" "$fixture" "$expected_fixture" "$actual_contract" "$archive"
  exit 0
fi
actual_fixture=$(git -C "$tree" hash-object "$fixture")
test "$actual_fixture" = "$expected_fixture"
test ! -e "$archive"
mv -- "$tree/$fixture" "$archive"
test "$(git hash-object "$archive")" = "$expected_fixture"
printf 'baseline=%s candidate=%s baseline_fixture=absent path=%s candidate_blob=%s actual_blob=%s contract=%s contract_blob=%s archive=%s\n' \
  "$baseline" "$candidate" "$fixture" "$expected_fixture" "$actual_fixture" "$contract" "$actual_contract" "$archive"
