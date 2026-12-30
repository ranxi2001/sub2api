package service

import (
	"context"
	"errors"
	"net"
	"time"
)

const (
	SettingKeyRetryMode = "retry_mode"
	RetryModeOff        = "off"
	RetryModeSafe       = "safe"
	RetryModeFull       = "full"
)

func ValidRetryMode(mode string) bool {
	switch mode {
	case RetryModeOff, RetryModeSafe, RetryModeFull:
		return true
	}
	return false
}

func normalizedRetryMode(mode string) string {
	if ValidRetryMode(mode) {
		return mode
	}
	return RetryModeSafe
}

// GatewayRetryMode only reads on a failed attempt. Bound the lookup so a
// settings outage cannot indefinitely hold an account slot during failover.
func (s *GatewayService) GatewayRetryMode(ctx context.Context) string {
	if s == nil || s.settingService == nil || s.settingService.settingRepo == nil || ctx == nil {
		return RetryModeSafe
	}
	dbCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	mode, err := s.settingService.settingRepo.GetValue(dbCtx, SettingKeyRetryMode)
	if err != nil {
		return RetryModeSafe
	}
	return normalizedRetryMode(mode)
}

// A transport failure may have been mapped to a synthetic 502/503. Preserve
// positive evidence at the transport boundary, before losing the typed error.
// A read/write timeout or EOF gives no guarantee about upstream execution.
const dialFailureReason GatewayFailureReason = "upstream_dial_failed"

func transportExecutionReason(err error) GatewayFailureReason {
	var op *net.OpError
	if errors.As(err, &op) {
		if op.Op == "dial" {
			return dialFailureReason
		}
		return ""
	}
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return dialFailureReason
	}
	return ""
}

// definitelyUnexecuted is deliberately binary. Unknown outcomes are possibly
// billed. Retryability, affinity and health policy never prove non-execution.
// In particular a relay can fail after submitting a paid generation.
func (e *UpstreamFailoverError) definitelyUnexecuted() bool {
	if e.HeaderTimeoutSubmitted || e.StreamFailedFrame != nil || e.StreamReadErrorCode != "" || e.SafeToFailoverAfterWrite || e.streamUsageLimitReached || e.Reason == FirstOutputTimeoutReason {
		return false
	}
	if e.Reason == AnthropicPrechargeRejectedReason || e.Reason == dialFailureReason || e.IsCredentialFailure() || e.QuotaRejectedBeforeExecution {
		return true
	}
	switch e.StatusCode {
	case 400, 401, 429, 529:
		// 400 reaches this check only after existing compatibility/failover rules.
		return true
	case 403:
		return e.Reason != GrokUnknownForbiddenReason && e.Reason != AnthropicSensitiveForbiddenReason
	}
	return false
}

// AllowsAutomaticRetry can only veto a candidate. It never grants a new
// retry budget or changes an account's scheduling state.
//   - NextAccountStop always wins, including in full mode.
//   - off blocks every upstream replay, including precharge rejection.
//   - full retains existing retry and switching rules.
//   - safe permits explicit precharge rejection and other unexecuted attempts.
//     ConnectionResetBeforeOutput is the sole uncertain exception: one
//     same-account replay, never an account switch.
func (e *UpstreamFailoverError) AllowsAutomaticRetry(mode string, sameAccount bool, retries int) bool {
	if !e.ShouldRetryNextAccount() {
		return false
	}
	switch mode {
	case RetryModeOff:
		return false
	case RetryModeFull:
		return true
	}
	if e.ConnectionResetBeforeOutput {
		return sameAccount && retries == 0 && !e.HeaderTimeoutSubmitted && e.StreamFailedFrame == nil
	}
	return e.definitelyUnexecuted()
}

func (s *GatewayService) allowUpstreamReplay(ctx context.Context, status int) bool {
	failure := UpstreamFailoverError{StatusCode: status}
	return failure.AllowsAutomaticRetry(s.GatewayRetryMode(ctx), true, 0)
}
