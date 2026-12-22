//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestBetaAllowlistMessages(t *testing.T) {
	const body = `{"model":"claude-sonnet-4-5","max_tokens":16,"messages":[{"role":"user","content":"test"}]}`
	const rules = `{"rules":[
		{"beta_token":"example-a","action":"filter","scope":"all","allow_group_ids":[41011]},
		{"beta_token":"example-b","action":"filter","scope":"all","allow_account_ids":[31]},
		{"beta_token":"example-c","action":"block","scope":"all","allow_group_ids":[41011]}
	]}`
	for _, tc := range []struct {
		name      string
		header    string
		accountID int64
		status    int
	}{
		{"group only", "example-a", 32, 200},
		{"account and group", "example-a, example-b", 31, 200},
		{"one filtered token", "example-a, example-b", 32, 400},
		{"explicit block", "example-a, example-c", 31, 400},
	} {
		t.Run(tc.name, func(t *testing.T) {
			account := poolAnthropicAccount(tc.accountID, 41011, 0)
			delete(account.Credentials, "model_mapping")
			account.Extra = map[string]any{"anthropic_passthrough": true}
			settings := service.NewSettingService(&staticHandlerSettingRepo{values: map[string]string{
				service.SettingKeyBetaPolicySettings: rules,
			}}, nil)
			h := newCompositePoolMessagesHarnessWithSettings(t, []*service.Account{account}, settings)
			h.group.Platform = service.PlatformAnthropic
			h.gwUpstream.respond = func(compositePoolUpstreamCall, int) *http.Response { return anthropicMessagesOKResponse() }
			c, rec := h.newRequest(t, "/v1/messages", body)
			c.Request.Header.Set("Anthropic-Beta", tc.header)
			h.handler.Messages(c)
			require.Equal(t, tc.status, rec.Code, rec.Body.String())
			calls := h.gwUpstream.snapshot()
			if tc.status == http.StatusBadRequest {
				require.Empty(t, calls)
				require.Empty(t, h.usageRepo.snapshot())
				return
			}
			require.Len(t, calls, 1)
			require.Equal(t, body, string(calls[0].Body))
			require.Len(t, h.usageRepo.snapshot(), 1)
		})
	}
}
