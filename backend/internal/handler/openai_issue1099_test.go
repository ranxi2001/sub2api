//go:build unit && issue1077

package handler

import "testing"

const issue1099Quota = `{"type":"error","status_code":429,"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`
const issue1099FailedQuota = `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}}`
const issue1099RateLimits = `{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":100}}}`

func TestIssue1099HandlerSamePOST(t *testing.T) {
	runIssue1077HandlerSamePOST(t, []issue1077HTTPCase{
		{name: "direct_quota", streamFailure: issue1099Quota, switches: 1, wantB: true},
		{name: "buffered_error", before: []string{issue1099RateLimits}, streamFailure: issue1099Quota, switches: 1, wantB: true},
		{name: "buffered_failed", before: []string{issue1099RateLimits}, streamFailure: issue1099FailedQuota, switches: 1, wantB: true},
	})
}
