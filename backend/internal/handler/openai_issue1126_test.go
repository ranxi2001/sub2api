//go:build unit && issue1077

package handler

import (
	"fmt"
	"testing"
)

const issue1126Assistant = `[{"role":"user","content":"synthetic text"},{"role":"assistant","content":"previous answer"},{"role":"user","content":"continue"}]`
const issue1126Tools = `[{"role":"user","content":"synthetic text"},{"type":"function_call","id":"fc_history","call_id":"fc_history","name":"lookup","arguments":"{}","status":"completed"},{"type":"function_call_output","call_id":"fc_history","output":"already completed fixture result"},{"role":"user","content":"continue"}]`
const issue1126Encrypted = `[{"role":"user","content":"synthetic text"},{"type":"reasoning","id":"rs_fixture","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"role":"user","content":"continue"}]`
const issue1126Combined = `[{"role":"user","content":"synthetic text"},{"role":"assistant","content":"previous answer"},{"type":"reasoning","id":"rs_fixture","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"type":"function_call","id":"fc_history","call_id":"fc_history","name":"lookup","arguments":"{}","status":"completed"},{"type":"function_call_output","call_id":"fc_history","output":"already completed fixture result"},{"role":"user","content":"continue"}]`

// OAuth store=false removes reasoning item IDs before either account receives the
// request. Keep all readable/ciphertext/tool fields in these explicit wire oracles.
const issue1126EncryptedWire = `[{"role":"user","content":"synthetic text"},{"type":"reasoning","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"role":"user","content":"continue"}]`
const issue1126CombinedWire = `[{"role":"user","content":"synthetic text"},{"role":"assistant","content":"previous answer"},{"type":"reasoning","encrypted_content":"synthetic-opaque-bytes-1126","summary":[]},{"type":"function_call","id":"fc_history","call_id":"fc_history","name":"lookup","arguments":"{}","status":"completed"},{"type":"function_call_output","call_id":"fc_history","output":"already completed fixture result"},{"role":"user","content":"continue"}]`

// Same production handler/service and real upstream HTTP/SSE or WS as #1077. The
// client makes one POST, with no client retries; the harness checks B's entire
// input, account identity, one terminal, generations, slots and usage rows.
func TestIssue1126HandlerFullHistorySamePOST(t *testing.T) {
	var cases []issue1077HTTPCase
	for _, shape := range []struct{ name, input, wire string }{
		{"assistant", issue1126Assistant, issue1126Assistant}, {"tools", issue1126Tools, issue1126Tools},
		{"encrypted", issue1126Encrypted, issue1126EncryptedWire}, {"combined", issue1126Combined, issue1126CombinedWire},
	} {
		for _, rejection := range []string{"credential", "quota", "direct_error", "buffered_error", "buffered_failed"} {
			tc := issue1077HTTPCase{name: shape.name + "_" + rejection, input: shape.input, wantInput: shape.wire, switches: 1, wantB: true}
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
	// Only acceleration changes: both configuration flags are explicitly true,
	// and both accounts receive the same combined history and refusal contract.
	legacy := true
	for _, transport := range []struct {
		name         string
		acceleration bool
	}{{"off", false}, {"on", true}} {
		acceleration := transport.acceleration
		cases = append(cases, issue1077HTTPCase{
			name:  "combined_credential_acceleration_" + transport.name,
			input: issue1126Combined, wantInput: issue1126CombinedWire,
			legacyCompatibility: &legacy, disableOwnerBinding: true, acceleration: &acceleration,
			switches: 1, wantB: true, status: 401,
			refusal: `{"error":{"type":"authentication_error","code":"token_invalidated","message":"Synthetic revoked token"}}`,
		}, issue1077HTTPCase{
			name:  "combined_quota_acceleration_" + transport.name,
			input: issue1126Combined, wantInput: issue1126CombinedWire,
			legacyCompatibility: &legacy, disableOwnerBinding: true, acceleration: &acceleration,
			switches: 1, wantB: true, status: 429,
			refusal: `{"error":{"type":"usage_limit_reached","code":"usage_limit_reached","message":"Synthetic quota exhausted","resets_in_seconds":300}}`,
		})
	}
	cases = append(cases,
		issue1077HTTPCase{name: "owner_optout_and_legacy", input: issue1126Combined, wantInput: issue1126CombinedWire, disableOwnerBinding: true, switches: 1, status: 401, refusal: `{"error":{"code":"token_revoked"}}`, wantB: true},
		issue1077HTTPCase{name: "known_usage", input: issue1126Combined, wantInput: issue1126CombinedWire, switches: 1, wantB: true, knownUsage: true, streamFailure: `{"type":"response.failed","response":{"id":"resp_A_used","error":{"code":"usage_limit_reached"},"usage":{"input_tokens":3,"output_tokens":1}}}`},
		issue1077HTTPCase{name: "budget_zero", input: issue1126Combined, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "no_eligible", input: issue1126Combined, switches: 1, noEligible: true, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "cancel", input: issue1126Combined, switches: 1, cancelClient: true, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "delivered", input: issue1126Combined, switches: 1, before: []string{`{"type":"response.output_text.delta","delta":"already delivered"}`}, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "unknown_execution", input: issue1126Combined, switches: 1, streamFailure: "close"},
		issue1077HTTPCase{name: "resource", input: issue1126Combined, switches: 1, extra: `,"conversation":"fixture-owned-conversation"`, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "pointer_only", rejectBeforeSelection: true, switches: 1, extra: `,"previous_response_id":"resp_pointer_only"`, streamFailure: issue1099Quota},
		issue1077HTTPCase{name: "generic_401", input: issue1126Combined, switches: 1, status: 401, refusal: `{"error":{"type":"authentication_error"}}`},
		issue1077HTTPCase{name: "short_throttle", input: issue1126Combined, switches: 1, streamFailure: `{"type":"error","status_code":429,"error":{"code":"rate_limit_exceeded"}}`},
	)
	runIssue1077HandlerSamePOST(t, cases)
}

// Complements the accelerated WS matrix above: the upstream accepts an ordinary
// HTTP POST with status 200, then rejects in SSE before any semantic output.
func TestIssue1126HandlerHTTPStreamTerminalMatrix(t *testing.T) {
	legacy, acceleration, acceleratedControl := true, false, true
	var cases []issue1077HTTPCase
	for _, rejection := range []struct {
		name, fields string
		status       int
	}{
		{"credential", `"type":"authentication_error","code":"token_invalidated","message":"Synthetic revoked token"`, 401},
		{"quota", `"type":"usage_limit_reached","code":"usage_limit_reached","message":"Synthetic quota exhausted","resets_in_seconds":300`, 429},
	} {
		for _, envelope := range []string{"error", "failed"} {
			failure := fmt.Sprintf(`{"type":"error","status_code":%d,"error":{%s}}`, rejection.status, rejection.fields)
			if envelope == "failed" {
				failure = fmt.Sprintf(`{"type":"response.failed","response":{"id":"resp_issue1126_A","status":"failed","error":{%s}}}`, rejection.fields)
			}
			for _, buffered := range []bool{false, true} {
				prefix := "direct"
				var before []string
				if buffered {
					prefix, before = "buffered", []string{issue1099RateLimits}
				}
				cases = append(cases, issue1077HTTPCase{
					name:  "combined_" + rejection.name + "_" + prefix + "_" + envelope + "_acceleration_off",
					input: issue1126Combined, wantInput: issue1126CombinedWire,
					legacyCompatibility: &legacy, disableOwnerBinding: true, acceleration: &acceleration,
					status: rejection.status, before: before, streamFailure: failure, switches: 1, wantB: true,
				})
			}
		}
	}
	// Preserve the accelerated strict/unknown-401 controls and check the ordinary
	// HTTP path's no-replay boundary after model output was already delivered.
	cases = append(cases,
		issue1077HTTPCase{
			name: "strict_credential_no_replay", input: issue1126Combined, wantInput: issue1126CombinedWire,
			disableLegacy: true, disableOwnerBinding: true, acceleration: &acceleratedControl,
			status: 401, refusal: `{"error":{"type":"authentication_error","code":"token_invalidated"}}`, switches: 1,
		},
		issue1077HTTPCase{
			name: "unknown_401_no_replay", input: issue1126Combined, wantInput: issue1126CombinedWire,
			legacyCompatibility: &legacy, disableOwnerBinding: true, acceleration: &acceleratedControl,
			status: 401, refusal: `{"error":{"type":"authentication_error"}}`, switches: 1,
		},
		issue1077HTTPCase{
			name: "delivered_no_replay", input: issue1126Combined, wantInput: issue1126CombinedWire,
			legacyCompatibility: &legacy, disableOwnerBinding: true, acceleration: &acceleration,
			status: 429, before: []string{`{"type":"response.output_text.delta","delta":"already delivered"}`},
			streamFailure: `{"type":"error","status_code":429,"error":{"type":"usage_limit_reached","code":"usage_limit_reached","resets_in_seconds":300}}`, switches: 1,
		},
	)
	runIssue1077HandlerSamePOST(t, cases)
}
