//go:build unit && issue1077

package handler

import "testing"

const issue1126Assistant = `[{"role":"user","content":"synthetic text"},{"role":"assistant","content":"previous answer"},{"role":"user","content":"continue"}]`
const issue1126Tools = `[{"role":"user","content":"synthetic text"},{"type":"function_call","id":"fc_history","call_id":"fc_history","name":"lookup","arguments":"{}","status":"completed"},{"type":"function_call_output","call_id":"fc_history","output":"already completed fixture result"},{"role":"user","content":"continue"}]`
const issue1126Encrypted = `[{"role":"user","content":"synthetic text"},{"type":"reasoning","id":"rs_fixture","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"role":"user","content":"continue"}]`
const issue1126Combined = `[{"role":"user","content":"synthetic text"},{"role":"assistant","content":"previous answer"},{"type":"reasoning","id":"rs_fixture","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"type":"function_call","id":"fc_history","call_id":"fc_history","name":"lookup","arguments":"{}","status":"completed"},{"type":"function_call_output","call_id":"fc_history","output":"already completed fixture result"},{"role":"user","content":"continue"}]`

// Same production handler/service and real upstream WS sockets as #1077. The
// client makes one POST, with no client retries; the harness checks B's entire
// input, account identity, one terminal, generations, slots and usage rows.
func TestIssue1126HandlerFullHistorySamePOST(t *testing.T) {
	var cases []issue1077HTTPCase
	for _, shape := range []struct{ name, input string }{
		{"assistant", issue1126Assistant}, {"tools", issue1126Tools},
		{"encrypted", issue1126Encrypted}, {"combined", issue1126Combined},
	} {
		for _, rejection := range []string{"credential", "quota", "direct_error", "buffered_error", "buffered_failed"} {
			tc := issue1077HTTPCase{name: shape.name + "_" + rejection, input: shape.input, switches: 1, wantB: true}
			switch rejection {
			case "credential":
				tc.status, tc.refusal = 401, `{"error":{"code":"token_invalidated"}}`
			case "quota":
				tc.status, tc.refusal = 429, `{"error":{"code":"usage_limit_reached"}}`
			case "direct_error":
				tc.streamFailure = issue1099Quota
			case "buffered_error":
				tc.before, tc.streamFailure = []string{issue1099RateLimits}, issue1099Quota
			case "buffered_failed":
				tc.before, tc.streamFailure = []string{issue1099RateLimits}, issue1099FailedQuota
			}
			cases = append(cases, tc)
		}
	}
	cases = append(cases,
		issue1077HTTPCase{name: "owner_optout_and_legacy", input: issue1126Combined, disableOwnerBinding: true, switches: 1, status: 401, refusal: `{"error":{"code":"token_revoked"}}`, wantB: true},
		issue1077HTTPCase{name: "known_usage", input: issue1126Combined, switches: 1, wantB: true, knownUsage: true, streamFailure: `{"type":"response.failed","response":{"id":"resp_A_used","error":{"code":"usage_limit_reached"},"usage":{"input_tokens":3,"output_tokens":1}}}`},
		issue1077HTTPCase{name: "budget_zero", input: issue1126Combined, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "no_eligible", input: issue1126Combined, switches: 1, noEligible: true, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "cancel", input: issue1126Combined, switches: 1, cancelClient: true, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "delivered", input: issue1126Combined, switches: 1, before: []string{`{"type":"response.output_text.delta","delta":"already delivered"}`}, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "unknown_execution", input: issue1126Combined, switches: 1, streamFailure: "close"},
		issue1077HTTPCase{name: "resource", input: issue1126Combined, switches: 1, extra: `,"conversation":"fixture-owned-conversation"`, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "pointer_only", switches: 1, extra: `,"previous_response_id":"resp_pointer_only"`, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "generic_401", input: issue1126Combined, switches: 1, status: 401, refusal: `{"error":{"type":"authentication_error"}}`},
		issue1077HTTPCase{name: "short_throttle", input: issue1126Combined, switches: 1, streamFailure: `{"type":"error","status_code":429,"error":{"code":"rate_limit_exceeded"}}`},
	)
	runIssue1077HandlerSamePOST(t, cases)
}
