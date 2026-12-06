//go:build unit && issue1077

package handler

import "testing"

const issue1099Quota = `{"type":"error","status_code":429,"error":{"type":"usage_limit_reached","message":"The usage limit has been reached"}}`
const issue1099FailedQuota = `{"type":"response.failed","response":{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","resets_in_seconds":300}}}`
const issue1099RateLimits = `{"type":"codex.rate_limits","rate_limits":{"primary":{"used_percent":100}}}`

func TestIssue1099HandlerSamePOST(t *testing.T) {
	runIssue1077HandlerSamePOST(t, []issue1077HTTPCase{
		{name: "handshake_state", handshakeState: true, streamFailure: issue1099Quota, switches: 1, wantB: true},
		{name: "direct_quota", streamFailure: issue1099Quota, switches: 1, wantB: true},
		{name: "buffered_error", before: []string{issue1099RateLimits}, streamFailure: issue1099Quota, switches: 1, wantB: true},
		{name: "buffered_failed", before: []string{issue1099RateLimits}, streamFailure: issue1099FailedQuota, switches: 1, wantB: true},
		{name: "created_committed", before: []string{`{"type":"response.created","response":{"id":"resp_A"}}`}, streamFailure: issue1099Quota, switches: 1},
		{name: "body_committed", before: []string{`{"type":"response.output_text.delta","delta":"partial"}`}, streamFailure: issue1099Quota, switches: 1},
		{name: "turn_state", turnState: "state-A", streamFailure: issue1099Quota, switches: 1},
		{name: "budget_zero", streamFailure: issue1099Quota},
		{name: "no_eligible", noEligible: true, streamFailure: issue1099Quota, switches: 1},
		{name: "cancel", cancelClient: true, streamFailure: issue1099Quota, switches: 1},
		{name: "close", streamFailure: "close", switches: 1},
		{name: "timeout", streamFailure: "timeout", switches: 1},
		{name: "status_conflict", streamFailure: `{"type":"error","status_code":500,"error":{"type":"usage_limit_reached"}}`, switches: 1},
		{name: "bound_resource", extra: `,"conversation":"conv_A"`, streamFailure: issue1099Quota, switches: 1},
		{name: "hosted_tool", extra: `,"tools":[{"type":"file_search","vector_store_ids":["vs_A"]}]`, streamFailure: issue1099Quota, switches: 1},
		{name: "generic_error", streamFailure: `{"type":"error","error":{"type":"server_error","message":"fixture failure"}}`, switches: 1},
		{name: "regional_sent", metered: true, streamFailure: issue1099Quota, switches: 1},
		{name: "known_usage_no_id", knownUsage: true, streamFailure: `{"type":"error","status_code":429,"error":{"type":"usage_limit_reached"},"usage":{"input_tokens":3,"output_tokens":1}}`, switches: 1, wantB: true},
		{name: "known_usage", knownUsage: true, streamFailure: `{"type":"response.failed","response":{"id":"resp_A_used","error":{"type":"usage_limit_reached"},"usage":{"input_tokens":3,"output_tokens":1}}}`, switches: 1, wantB: true},
		{name: "next_tool_turn", followup: true, extra: `,"instructions":"fixture instruction","tools":[{"type":"function","name":"lookup","parameters":{"type":"object","properties":{"n":{"type":"integer","maximum":9007199254740993}}}}]`, streamFailure: issue1099Quota, switches: 1, wantB: true},
	})
}
