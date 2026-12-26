//go:build unit

package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"syscall"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const toolResultPoolFixture = `{"error":{"code":"no_available_accounts","type":"upstream_error","message":"No available accounts for this request","request_id":"fixture"},"request_id":"fixture"}`

func TestOpenAIToolResultPoolRefusal(t *testing.T) {
	require.True(t, openAIToolResultPoolRefusal([]byte(toolResultPoolFixture)))
	for name, body := range map[string]string{
		"generic":       strings.Replace(toolResultPoolFixture, "no_available_accounts", "upstream_error", 1),
		"echo":          strings.Replace(toolResultPoolFixture, "No available", "input: No available", 1),
		"extra_status":  strings.Replace(toolResultPoolFixture, `"error":`, `"status":"completed","error":`, 1),
		"usage":         strings.Replace(toolResultPoolFixture, `"type":`, `"usage":{},"type":`, 1),
		"duplicate":     strings.Replace(toolResultPoolFixture, `"code":`, `"co\u0064e":"unrelated","code":`, 1),
		"nested_output": strings.Replace(toolResultPoolFixture, `"fixture"`, `{"output":[]}`, 1),
		"partial":       toolResultPoolFixture[:len(toolResultPoolFixture)-1],
		"trailing":      toolResultPoolFixture + "{}",
		"oversize":      toolResultPoolFixture + strings.Repeat(" ", 32*1024),
		"plain":         "No available accounts for this request",
		"wallet":        `{"error":{"message":"Insufficient account balance"}}`,
	} {
		t.Run(name, func(t *testing.T) { require.False(t, openAIToolResultPoolRefusal([]byte(body))) })
	}
}

const toolHistoryFixture = `{"input":[{"type":"function_call","call_id":"f","name":"test","arguments":"{}"},{"type":"function_call_output","call_id":"f","output":"done"}]}`

func TestOpenAIToolResultHistoryPortable(t *testing.T) {
	require.True(t, openAIToolResultHistoryPortable([]byte(toolHistoryFixture)))
	for name, body := range map[string]string{
		"reference":      strings.Replace(toolHistoryFixture, `"input":[`, `"input":[{"type":"item_reference","id":"f"},`, 1),
		"pointer":        strings.Replace(toolHistoryFixture, `"input":`, `"previous_response_id":"prior","input":`, 1),
		"owned_file":     strings.Replace(toolHistoryFixture, `"done"`, `{"file_id":"file_example"}`, 1),
		"unpaired":       strings.Replace(toolHistoryFixture, `"f"`, `"other"`, 1),
		"incomplete":     strings.Replace(toolHistoryFixture, `"output":`, `"status":"incomplete","output":`, 1),
		"reference_only": `{"input":[{"type":"item_reference","id":"f"},{"type":"function_call_output","call_id":"f","output":"done"}]}`,
		"reverse_order":  `{"input":[{"type":"function_call_output","call_id":"f","output":"done"},{"type":"function_call","call_id":"f"}]}`,
	} {
		t.Run(name, func(t *testing.T) { require.False(t, openAIToolResultHistoryPortable([]byte(body))) })
	}
}

func TestOpenAIToolResultHTTPDecision(t *testing.T) {
	for _, name := range []string{"400", "502", "503", "strict", "pointer", "conversation", "compaction", "omitted", "omitted400", "not_tool", "no_delivery", "canceled", "written", "committed", "ws", "oauth", "read_error", "length_mismatch", "second_attempt", "quota", "wallet", "sse"} {
		t.Run(name, func(t *testing.T) {
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
			account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
			r := &openAIAgentRecoveryRequest{disableOwnerBinding: true, toolResult: true, items: [][32]byte{{1}}, owner: &openAIAgentRecoveryBinding{accountID: 1}, replaySource: []byte(toolHistoryFixture), delivery: &openAIAgentRecoveryDelivery{}}
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), openAIAgentRecoveryContextKey{}, r))
			defer cancel()
			resp := &http.Response{StatusCode: 502}
			attempts := 1
			switch name {
			case "400":
				resp.StatusCode = 400
			case "503":
				resp.StatusCode = 503
			case "strict":
				r.disableOwnerBinding = false
			case "pointer":
				r.previousResponseID = "resp_prior"
			case "conversation":
				r.replaySource = []byte(`{"conversation":"prior"}`)
			case "compaction":
				r.nativeCompaction = true
			case "omitted":
				r.omittedHistory = true
			case "omitted400":
				r.omitted400History = true
			case "not_tool":
				r.toolResult = false
			case "no_delivery":
				r.delivery = nil
			case "canceled":
				cancel()
			case "written":
				c.Writer.WriteHeaderNow()
			case "committed":
				MarkResponseCommitted(c)
			case "ws":
				SetOpenAIClientTransport(c, OpenAIClientTransportWS)
			case "oauth":
				account.Type = AccountTypeOAuth
			case "length_mismatch":
				resp.ContentLength = int64(len(toolResultPoolFixture) + 1)
			case "second_attempt":
				attempts = 2
			case "quota":
				resp.StatusCode = 429
			case "wallet":
				resp.StatusCode = 403
			case "sse":
				resp.StatusCode = 200
			}
			got := openAIToolResultHTTPDecision(ctx, c, account, resp, []byte(toolResultPoolFixture), name != "read_error", attempts)
			require.Equal(t, name == "400" || name == "502" || name == "503", got == OpenAIToolResultPoolRejected)
			if name == "pointer" {
				r.owner, r.items, r.disableOwnerBinding = nil, nil, false
				uncertain := []byte(`{"error":{"message":"Server is overloaded (request_id=fixture)"}}`)
				require.Equal(t, OpenAIToolResultDeliveryUnknown, openAIToolResultHTTPDecision(ctx, c, account, resp, uncertain, true, 1))
			}
		})
	}
}

func TestOpenAIToolResultConnectionResetDoesNotReplay(t *testing.T) {
	for _, stage := range []string{"headers", "stream"} {
		t.Run(stage, func(t *testing.T) {
			upstream := &openAIResetRetryUpstream{}
			if stage == "headers" {
				upstream.errors = []error{syscall.ECONNRESET}
			} else {
				upstream.responses = []*http.Response{openAIResetRetryStreamResponse("reset", &openAIStreamReadThenErrorCloser{reader: strings.NewReader(""), err: syscall.ECONNRESET})}
			}
			c, _, body, svc := newOpenAIResetRetryForward(t, upstream, nil)
			account := newOpenAIResetRetryAccount()
			recovery := &openAIAgentRecoveryRequest{toolResult: true, model: "gpt-5.5", owner: &openAIAgentRecoveryBinding{accountID: account.ID, config: openAIAgentRecoveryConfig(account, "gpt-5.5")}}
			ctx := context.WithValue(c.Request.Context(), openAIAgentRecoveryContextKey{}, recovery)
			c.Request = c.Request.WithContext(ctx)
			_, err := svc.Forward(ctx, c, account, body)
			require.Error(t, err)
			require.Len(t, upstream.requests, 1)
		})
	}
}

func TestOpenAIToolResultProtectedWithoutReceipt(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	SetOpenAIClientTransport(c, OpenAIClientTransportHTTP)
	account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
	// Even with complete history and cross-account routing enabled, a
	// missing receipt cannot qualify a request for another send.
	r := &openAIAgentRecoveryRequest{disableOwnerBinding: true, toolResult: true, items: [][32]byte{{1}}, replaySource: []byte(toolHistoryFixture)}
	ctx := context.WithValue(context.Background(), openAIAgentRecoveryContextKey{}, r)
	for _, tc := range []struct {
		name   string
		status int
		body   string
		want   GatewayFailureReason
	}{
		{"ambiguous", 502, `{"error":{"type":"upstream_error"}}`, OpenAIToolResultDeliveryUnknown},
		{"explicit_refusal", 502, toolResultPoolFixture, OpenAIToolResultRouteBound},
		{"not_502", 503, toolResultPoolFixture, ""},
		{"capacity", 502, `{"error":{"message":"Selected model is at capacity."}}`, ""},
		{"access", 502, `{"error":{"code":"deactivated_workspace"}}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := openAIToolResultHTTPDecision(ctx, c, account, &http.Response{StatusCode: tc.status}, []byte(tc.body), true, 1)
			require.Equal(t, tc.want, got)
		})
	}
}

func TestOpenAIToolResultPoolBackoffScope(t *testing.T) {
	for _, name := range []string{"ambiguous", "not_pool_retry", "capacity", "canceled", "committed", "written", "route_bound"} {
		t.Run(name, func(t *testing.T) {
			svc := &OpenAIGatewayService{}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			account := openAIHealthPoolAccount()
			account.Credentials["pool_mode_retry_status_codes"] = []any{float64(502)}
			const model = "gpt-5.1"
			decision := OpenAIToolResultDeliveryUnknown
			switch name {
			case "canceled":
				cancel()
			case "committed":
				MarkResponseCommitted(c)
			case "written":
				c.Writer.WriteHeaderNow()
			case "route_bound":
				decision = OpenAIToolResultRouteBound
			}
			for attempt := range 2 {
				failure := &UpstreamFailoverError{StatusCode: http.StatusBadGateway, RetryableOnSameAccount: name != "not_pool_retry", RequestScopedTransient: name == "capacity"}
				svc.applyOpenAIToolResultHTTPDecision(ctx, c, account, model, failure, decision)
				require.False(t, failure.RetryableOnSameAccount)
				require.False(t, failure.ShouldRetryNextAccount())
				require.Equal(t, decision, failure.Reason)
				if name == "ambiguous" {
					_, _, eligible := classifyOpenAIAPIKeyHealthFailure(failure)
					require.False(t, eligible, "model backoff must not also trip the account breaker")
				}
				require.Equal(t, name == "ambiguous" && attempt == 1, svc.isOpenAIAccountModelRuntimeBlocked(account, model))
			}
			require.False(t, svc.isOpenAIAccountModelRuntimeBlocked(account, "gpt-5.2"))
			svc.ReportOpenAIAccountScheduleResult(account, model, true, nil)
			require.False(t, svc.isOpenAIAccountModelRuntimeBlocked(account, model))
		})
	}
}
