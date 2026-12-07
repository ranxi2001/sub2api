#!/usr/bin/env bash
# Disposable historical RED only. The old weekly policy predates the OAuth
# capacity notifications. Restore their pre-feature caller and exclude only
# the later notification tests. Keep the capacity observer used by pool policy;
# it calls the restored historical weekly parser, never a candidate replacement.
set -euo pipefail
tree=$(git -C "$1" rev-parse --show-toplevel)
before=561634410c76886c208086ba7a387af907a6bafc
caller=backend/internal/service/account_ops_notification.go
caller_before=5dde7eb77044e152b2fff86a3cf7efb9fcf645e5
caller_candidate=460a850a5f3040b94155c48a5bbc7007aaeb6bbb
leaves=(backend/internal/service/account_ops_oauth_capacity_test.go)
candidate_blobs=(c369e2c3fd6fe9bb30db1f81b951a4f3fe4a48e7)
observer=backend/internal/service/account_ops_oauth_capacity.go
test "$(git hash-object "$tree/$observer")" = 9f749c92e8a07f1bc382be0edf98abf3a5316295
# Refuse to apply this closure to candidate GREEN or an unreviewed old policy.
test "$(git hash-object "$tree/backend/internal/service/openai_disable_scheduling_429.go")" = ab9d5251a4acec7c17b0adb0f21ae59a71f89067
if ! git -C "$tree" cat-file -e "$before^{commit}" 2>/dev/null; then
  git -C "$tree" fetch --no-tags --depth=1 origin "$before"
fi
test "$(git -C "$tree" rev-parse "$before:$caller")" = "$caller_before"
test "$(git -C "$tree" rev-parse "HEAD:$caller")" = "$caller_candidate"
test "$(git hash-object "$tree/$caller")" = "$caller_candidate"
for i in "${!leaves[@]}"; do
  leaf=${leaves[$i]}
  if git -C "$tree" cat-file -e "$before:$leaf" 2>/dev/null; then
    printf 'notification compatibility leaf unexpectedly present: %s\n' "$leaf" >&2
    exit 1
  fi
  test "$(git -C "$tree" rev-parse "HEAD:$leaf")" = "${candidate_blobs[$i]}"
  test "$(git hash-object "$tree/$leaf")" = "${candidate_blobs[$i]}"
  if grep -Eq '^func Test(OAuth429WeeklyOnly|Issue715)' "$tree/$leaf"; then
    printf 'notification compatibility contains selected regression: %s\n' "$leaf" >&2
    exit 1
  fi
done
git -C "$tree" diff --exit-code -- '*_test.go'
git -C "$tree" show "$before:$caller" > "$tree/$caller"
test "$(git hash-object "$tree/$caller")" = "$caller_before"
printf 'notification compatibility baseline=%s path=%s candidate=%s red=%s\n' "$before" "$caller" "$caller_candidate" "$caller_before"
for i in "${!leaves[@]}"; do
  leaf=${leaves[$i]}
  rm -- "$tree/$leaf"
  test ! -e "$tree/$leaf"
  printf 'notification compatibility baseline=%s path=%s baseline_blob=absent candidate=%s red=absent\n' "$before" "$leaf" "${candidate_blobs[$i]}"
done
git -C "$tree" diff --exit-code -- '*_test.go' ":!${leaves[0]}"
