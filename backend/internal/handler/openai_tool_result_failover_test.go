//go:build unit

package handler

import (
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIResponsesToolResultFailover(t *testing.T) {
	const ambiguous = `{"error":{"code":"upstream_error","type":"upstream_error","message":"The service is temporarily unavailable. Please retry later."}}`
	const rejected = `{"error":{"code":"no_available_accounts","type":"upstream_error","message":"No available accounts for this request"}}`
	const wallet = `{"error":{"message":"Insufficient account balance"}}`
	const session = "fixture-tool-result"

	for _, tc := range []struct {
		name, failure  string
		status         int
		disableBinding bool
		wantIDs        []int64
	}{
		{"strict_ambiguous", ambiguous, 502, false, []int64{1, 1}},
		{"full_history_ambiguous", ambiguous, 502, true, []int64{1, 1}},
		{"full_history_rejected", rejected, 502, true, []int64{1, 1, 2}},
		{"pool_400", rejected, 400, true, []int64{1, 1, 2}},
		{"pool_503", rejected, 503, true, []int64{1, 1, 2}},
		{"no_backup", rejected, 502, true, []int64{1, 1}},
		{"missing_code", `{"error":{"message":"temporary failure (request_id=fixture)"}}`, 502, false, []int64{1, 1}},
		{"wallet_403", wallet, 403, true, []int64{1, 1, 2}},
		{"strict_wallet_403", wallet, 403, false, []int64{1, 1}},
		{"strict_rejected", rejected, 502, false, []int64{1, 1}},
	} {
		for _, stream := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/stream=%t", tc.name, stream), func(t *testing.T) {
				accounts := issue715Accounts()
				for i := range accounts {
					accounts[i].Type = service.AccountTypeAPIKey
					accounts[i].Credentials = map[string]any{"api_key": fmt.Sprintf("fixture-key-%d", i+1)}
				}
				accounts[0].Credentials["pool_mode"] = true
				accounts[0].Credentials["pool_mode_retry_count"] = 3
				accounts[0].Credentials["pool_mode_retry_status_codes"] = []any{http.StatusBadGateway}

				completed := func(id, output string) *http.Response {
					body := fmt.Sprintf(`{"id":%q,"model":"gpt-5.1","status":"completed","error":null,"output":[%s],"usage":{"input_tokens":5,"output_tokens":3}}`, id, output)
					if stream {
						return poolCapacityResponse(200, "text/event-stream", "data: {\"type\":\"response.completed\",\"response\":"+body+"}\n\ndata: [DONE]\n\n", "")
					}
					return poolCapacityResponse(200, "application/json", body, "")
				}
				followup := issue715Body(true, stream)
				call := gjson.Get(followup, "input.#(type==function_call)").Raw
				upstream := newAstraProCapturedUpstream(
					completed("resp_producer", issue715Agent+","+call),
					poolCapacityResponse(tc.status, "application/json", tc.failure, ""),
					completed("resp_backup", `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"existing ledger balance 18"}]}`),
				)
				if tc.name == "no_backup" {
					accounts = accounts[:1]
				}
				h := newOpenAIResponsesFailoverTestHandler(t, upstream, accounts...)
				h.cfg.Gateway.DisableEncryptedAgentOwnerBinding = tc.disableBinding
				initial := strings.Replace(issue715Body(false, stream), issue715Agent+",", "", 1)
				status, answer := issue715Request(t, h, initial, 99, session, false)
				require.Equal(t, http.StatusOK, status, answer)
				first := issue758CompletedResponse(t, answer, stream)
				require.JSONEq(t, issue715Agent, first.Get("output.0").Raw)
				require.JSONEq(t, call, first.Get("output.1").Raw)

				if !tc.disableBinding {
					accounts[0].Priority = 100 // Only the delivered owner should override B's priority.
				}
				c, rec := newIssue715Context(t, followup)
				c.Request.Header.Set("session_id", session)
				h.Responses(c)

				_, ids, bodies := upstream.snapshot()
				require.Equal(t, tc.wantIDs, ids, rec.Body.String())
				for _, body := range bodies[1:] {
					require.JSONEq(t, gjson.Get(followup, "input").Raw, gjson.GetBytes(body, "input").Raw)
				}
				events := c.MustGet(service.OpsUpstreamErrorsKey).([]*service.OpsUpstreamErrorEvent)
				require.Len(t, events, 1)
				require.Equal(t, tc.status, events[0].UpstreamStatusCode)
				require.EqualValues(t, 1, events[0].AccountID)
				require.NotContains(t, rec.Body.String(), "Insufficient account balance")
				require.NotContains(t, rec.Body.String(), "request_id=fixture")
				if tc.name == "no_backup" {
					require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
					require.NotContains(t, rec.Body.String(), "available accounts")
					require.NotContains(t, rec.Body.String(), "tool_result_pool_rejected")
					return
				}
				if tc.status == 403 && !tc.disableBinding {
					require.Equal(t, http.StatusBadGateway, rec.Code)
					return
				}
				if len(tc.wantIDs) == 3 {
					require.Equal(t, "failover", events[0].Kind)
					if tc.failure == rejected {
						require.Equal(t, "tool_result_pool_rejected", events[0].Reason)
					}
					require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
					result := issue758CompletedResponse(t, rec.Body.String(), stream)
					require.Equal(t, "existing ledger balance 18", result.Get("output.0.content.0.text").String())
					require.NotContains(t, rec.Body.String(), "response.failed")
					return
				}
				require.True(t, service.OpenAIAgentToolResultContinuation(c.Request.Context()))
				require.Equal(t, "http_error", events[0].Kind)
				wantCode := "tool_result_route_bound"
				if tc.failure != rejected {
					wantCode = "tool_result_delivery_unknown"
				}
				require.Equal(t, wantCode, events[0].Reason)
				require.Equal(t, http.StatusConflict, rec.Code, rec.Body.String())
				require.Equal(t, "false", rec.Header().Get("X-Should-Retry"))
				require.Equal(t, wantCode, gjson.GetBytes(rec.Body.Bytes(), "error.code").String())
				require.Equal(t, http.StatusBadGateway, c.GetInt(service.OpsUpstreamStatusCodeKey))
				require.NotContains(t, rec.Body.String(), "upstream")
				require.NotContains(t, rec.Body.String(), "available accounts")
			})
		}
	}
}
