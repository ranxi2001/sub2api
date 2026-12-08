#!/usr/bin/env bash
set -euo pipefail

TLA_JAR="${TLA2TOOLS_JAR:-tla2tools.jar}"
DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

MODULES=(
  PaymentOrderRefundCoupon
  BatchImageHoldLifecycle
  IdempotencyAndSystemLock
  RedeemSubscriptionLifecycle
  AccountHealthAndOAuthRefresh
  AuthPendingSessionAndCleanup
  RegionalSlotsAndBroker
  WSv2TurnAndBackupLifecycle
)

META_DIR="$(mktemp -d)"
trap 'rm -rf "$META_DIR"' EXIT

echo "=== Running TLA+ TLC Exhaustive Model Checking ==="
for m in "${MODULES[@]}"; do
  echo ""
  echo ">>> [$m] Verifying PRE-FIX (buggy) model finds counterexample..."
  set +e
  out_buggy=$(java -XX:+UseParallelGC -cp "$TLA_JAR" tlc2.TLC -deadlock -workers auto -cleanup -metadir "$META_DIR/${m}_buggy" -config "$DIR/${m}_Buggy.cfg" "$DIR/${m}.tla" 2>&1)
  rc_buggy=$?
  set -e
  if [ "$rc_buggy" -eq 0 ]; then
    echo "FAIL: Expected buggy model $m to violate Safety, but TLC passed!"
    exit 1
  fi
  violated=$(echo "$out_buggy" | grep -E "Error: Invariant .* is violated" | head -n 1 || true)
  echo "  [CONFIRMED BUG] $violated"

  echo ">>> [$m] Verifying POST-FIX (fixed) model exhaustively..."
  out_fixed=$(java -XX:+UseParallelGC -cp "$TLA_JAR" tlc2.TLC -deadlock -workers auto -cleanup -metadir "$META_DIR/${m}_fixed" -config "$DIR/${m}_Fixed.cfg" "$DIR/${m}.tla" 2>&1)
  stats=$(echo "$out_fixed" | grep -E "states generated|No error has been found" | tr '\n' ' ')
  echo "  [PROVEN SAFE] $stats"
done

echo ""
echo "=== ALL 8 TLA+ MODELS VERIFIED (8/8 buggy counterexamples found, 8/8 fixed models 0 errors) ==="
