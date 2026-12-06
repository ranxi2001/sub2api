#!/usr/bin/env bash
# Historical RED assemblies only: keep the payload context API required by the
# Anthropic caller and repository, without the later recovery compression policy.
set -euo pipefail
baseline=77b2048762bd06480c3c444a0b5ad65d52f3f00e
target=backend/internal/service/http_upstream_profile.go
expected_historical=e4dec1a7ea95ea71cc10b74a2edd8f4f80ea5461
expected_source=9cb43768eb74455fb368b59c05f9cfaec0ba96dd
expected_overlay=a07e3d0806ba16c4618641149789c86dea25f6e7
test "$(git hash-object "$target")" = "$expected_historical"
# The pinned compression transport must not call the removed policy helper.
compression=backend/internal/repository/upstream_request_compression.go
test "$(git hash-object "$compression")" = "$(git rev-parse "dd263b60c5880531f2b1c9e5eb659a257542f50b:$compression")"
git fetch --no-tags --depth=1 origin "$baseline"
test "$(git rev-parse "$baseline:$target")" = "$expected_source"
git restore --source="$baseline" -- "$target"
test "$(git hash-object "$target")" = "$expected_source"
sed -i '/^\/\/ Keep single-submission and send-evidence paths on their original wire body\.$/,/^}$/d' "$target"
actual=$(git hash-object "$target")
test "$actual" = "$expected_overlay"
printf 'payload compatibility baseline=%s path=%s source_blob=%s expected_overlay=%s tested_overlay=%s\n' \
  "$baseline" "$target" "$expected_source" "$expected_overlay" "$actual"
