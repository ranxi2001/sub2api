#!/usr/bin/env bash
set -euo pipefail

if [ "$#" -ne 1 ]; then
  echo 'usage: QQBOT_TEST_DSN=<fixture DSN> bash .github/scripts/qqbot-postgres-evidence.sh OUTPUT_DIR' >&2
  exit 2
fi
: "${QQBOT_TEST_DSN:?QQBOT_TEST_DSN must point to a disposable PostgreSQL database}"
mkdir -p "$1"
evidence_dir="$(cd "$1" && pwd)"
repo_dir="$(cd "$(dirname "$0")/../.." && pwd)"
cd "$repo_dir/backend"
git rev-parse HEAD | tee "$evidence_dir/head.txt"
go version | tee "$evidence_dir/toolchain.txt"

cases=(
  TestQQBotQueueWorkersFollowSavedConfig
  TestQQBotWorkerConfigReadFailurePausesPolling
  TestQQBotDisabledJobCannotReturnToQueue
  TestQQBotJobClaimsStayBoundedAcrossInstances
  TestRepairF3RunningGenerationCannotSendAfterRevocation
  TestRepairF3ConfigSaveOrdersWithFinalHTTPBoundary
  TestRepairR3ModerationRevocationAfterTokenWait
  TestRepairR3ModerationDispatchHoldsConfigFence
)
case_pattern="$(IFS='|'; printf '^(%s)$' "${cases[*]}")"
race_log="$evidence_dir/race.log"
polling_log="$evidence_dir/polling.log"

go test -mod=readonly -v -race -tags=integration -count=1 -timeout=5m \
  ./internal/qqbot -run "$case_pattern" 2>&1 | tee "$race_log"
bash "$repo_dir/.github/scripts/assert-test-log-clean.sh" green "$race_log"
for test_name in "${cases[@]}"; do
  if ! grep -Fxq "=== RUN   $test_name" "$race_log" || ! grep -Fq -- "--- PASS: $test_name (" "$race_log"; then
    echo "missing RUN/PASS for $test_name" >&2
    exit 1
  fi
done

go test -mod=readonly -v -tags=integration,qqbotpoll -count=1 -timeout=5m \
  ./internal/qqbot -run '^TestQQBotPollingQueryCounts$' 2>&1 | tee "$polling_log"
bash "$repo_dir/.github/scripts/assert-test-log-clean.sh" green "$polling_log"
for sample in default_disabled cross_instance_disable; do
  if ! grep -Fq "SQL_CALLS sample=$sample seconds=90 job_counts=0 job_candidates=0 moderation_candidates=0" "$polling_log"; then
    echo "missing zero-count SQL sample for $sample" >&2
    exit 1
  fi
done
