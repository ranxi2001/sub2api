//go:build unit

package handler

import (
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAnthropicMessagesPrechargeFailover(t *testing.T) {
	const failure = `{"error":{"message":"预扣费额度失败, 用户剩余额度: ＄0.12, 需要预扣费额度: ＄1.23 (request id: sample-one) (request id: sample-two)","type":"new_api_error"}}`
	const permission = `{"error":{"message":"Permission denied","type":"new_api_error"}}`
	const sse = `event: message_start
data: {"type":"message_start","message":{"id":"msg_backup","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[],"usage":{"input_tokens":12,"output_tokens":0}}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}

event: message_stop
data: {"type":"message_stop"}

`

	for _, tc := range []struct {
		name                 string
		status               int
		stream, pool, single bool
		ambiguous, noSwitch  bool
	}{
		{name: "backup_succeeds", status: http.StatusOK},
		{name: "stream_backup_succeeds", status: http.StatusOK, stream: true},
		{name: "pool_skips_same_account_retries", status: http.StatusOK, pool: true},
		{name: "switches_exhausted", status: http.StatusBadGateway},
		{name: "no_backup", status: http.StatusBadGateway, single: true},
		{name: "permission_denied", status: http.StatusForbidden},
		{name: "sensitive_with_usage", status: http.StatusBadGateway, ambiguous: true},
		{name: "switch_budget_zero", status: http.StatusBadGateway, noSwitch: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			primary := poolAnthropicAccount(40301, 41011, 0)
			backup := poolAnthropicAccount(40302, 41011, 10)
			accounts := []*service.Account{primary, backup}
			if tc.single {
				accounts = accounts[:1]
			}
			if tc.pool {
				primary.Credentials["pool_mode"] = true
				primary.Credentials["pool_mode_retry_count"] = 3
				require.Equal(t, 3, primary.GetPoolModeRetryCount())
			}
			for _, account := range accounts {
				delete(account.Credentials, "model_mapping")
				account.Credentials["api_key"] = fmt.Sprintf("fixture-%d", account.ID)
				account.Extra = map[string]any{"anthropic_passthrough": true}
			}

			// Reuse the in-memory HTTP transport with a native Anthropic group.
			h := newCompositePoolMessagesHarness(t, accounts)
			h.group.Platform = service.PlatformAnthropic
			h.handler.maxAccountSwitches = 1
			if tc.noSwitch {
				h.handler.maxAccountSwitches = 0
			}
			request := fmt.Sprintf(`{ "model":"claude-sonnet-4-5", "stream":%t, "max_tokens":16, "messages":[{"role":"user","content":"synthetic"}] }`, tc.stream)
			c, rec := h.newRequest(t, "/v1/messages", request)
			h.gwUpstream.respond = func(call compositePoolUpstreamCall, _ int) *http.Response {
				require.False(t, c.Writer.Written(), "response committed before upstream selection completed")
				require.True(t, c.GetBool("anthropic_payload_passthrough"))
				if call.AccountID == backup.ID && tc.status == http.StatusOK {
					if tc.stream {
						return &http.Response{
							StatusCode: http.StatusOK,
							Header:     http.Header{"Content-Type": {"text/event-stream"}},
							Body:       io.NopCloser(strings.NewReader(sse)),
						}
					}
					return anthropicMessagesOKResponse()
				}
				body := failure
				if tc.ambiguous {
					body = strings.Replace(failure, `{"error":`, `{"usage":{"input_tokens":42},"error":`, 1)
				}
				if tc.status == http.StatusForbidden {
					body = permission
				}
				return &http.Response{
					StatusCode: http.StatusForbidden,
					Header:     http.Header{"Content-Type": {"application/json"}, "X-Request-Id": {"sample-header"}},
					Body:       io.NopCloser(strings.NewReader(body)),
				}
			}

			h.handler.Messages(c)

			calls := h.gwUpstream.snapshot()
			wantCalls := len(accounts)
			if tc.status == http.StatusForbidden || tc.ambiguous || tc.noSwitch {
				wantCalls = 1
			}
			require.Len(t, calls, wantCalls)
			for i, account := range accounts[:wantCalls] {
				require.Equal(t, account.ID, calls[i].AccountID)
				require.Equal(t, account.Credentials["api_key"], calls[i].APIKeyHeader)
				require.Equal(t, request, string(calls[i].Body))
			}
			require.Equal(t, tc.status, rec.Code)
			logs := h.usageRepo.snapshot()
			if tc.status == http.StatusOK {
				require.Len(t, logs, 1)
				require.Equal(t, backup.ID, logs[0].AccountID)
			} else {
				require.Empty(t, logs)
			}
			if tc.status == http.StatusForbidden {
				require.Equal(t, permission, rec.Body.String())
				return
			}
			wire := fmt.Sprint(rec.Result().Header) + rec.Body.String()
			for _, marker := range []string{"预扣费", "剩余额度", "0.12", "1.23", "new_api_error", "sample-one", "sample-two", "sample-header"} {
				require.NotContains(t, wire, marker)
			}
			if tc.stream {
				require.Contains(t, rec.Header().Get("Content-Type"), "text/event-stream")
				require.Equal(t, sse, rec.Body.String())
			} else if tc.status == http.StatusOK {
				want := anthropicMessagesOKResponse()
				defer want.Body.Close()
				body, err := io.ReadAll(want.Body)
				require.NoError(t, err)
				require.Equal(t, body, rec.Body.Bytes())
			} else {
				require.JSONEq(t, `{"type":"error","error":{"type":"upstream_error","message":"Upstream service temporarily unavailable"}}`, rec.Body.String())
			}
		})
	}
}
