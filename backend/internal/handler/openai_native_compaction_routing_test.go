//go:build unit

package handler

import (
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestHTTPNativeCompactionRespectsForceOff(t *testing.T) {
	const body = `{"model":"gpt-5.6-sol","stream":true,"input":[{"type":"message","role":"user","content":"fixture"},{"type":"compaction_trigger"}]}`
	for _, accountType := range []string{service.AccountTypeAPIKey, service.AccountTypeOAuth} {
		t.Run(accountType, func(t *testing.T) {
			accounts := issue715AccountsOfType(accountType)
			accounts[0].Extra = map[string]any{"openai_compact_mode": service.OpenAICompactModeForceOff}
			accounts[1].Extra = map[string]any{"openai_compact_supported": false}
			accounts[1].Credentials["compact_model_mapping"] = map[string]any{"gpt-5.6-sol": "legacy-only"}

			upstream := newAstraProCapturedUpstream(openAIResponsesSSEOKResponse("gpt-5.6-sol"))
			h := newOpenAIResponsesFailoverTestHandler(t, upstream, accounts...)
			c, rec := newAstraProFailoverContext(t, body)
			h.Responses(c)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			urls, ids, bodies := upstream.snapshot()
			require.Equal(t, []int64{accounts[1].ID}, ids)
			require.NotContains(t, urls[0], "/responses/compact")
			require.Equal(t, "gpt-5.6-sol", gjson.GetBytes(bodies[0], "model").String())
			require.True(t, service.HasCompactionTriggerInInput(bodies[0]))

			blocked := newAstraProCapturedUpstream()
			h = newOpenAIResponsesFailoverTestHandler(t, blocked, accounts[0])
			c, rec = newAstraProFailoverContext(t, body)
			h.Responses(c)
			require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
			require.NotContains(t, rec.Body.String(), "compact_not_supported")
			_, ids, _ = blocked.snapshot()
			require.Empty(t, ids)

			// A historical compaction item does not request another compaction.
			const history = `{"model":"gpt-5.6-sol","stream":true,"input":[{"type":"compaction","encrypted_content":"fixture"},{"type":"message","role":"user","content":"continue"}]}`
			ordinary := newAstraProCapturedUpstream(openAIResponsesSSEOKResponse("gpt-5.6-sol"))
			h = newOpenAIResponsesFailoverTestHandler(t, ordinary, accounts[0])
			// Permit opaque history under the independent long-context policy.
			c, rec = newIssue715Context(t, history)
			h.Responses(c)
			require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
			_, ids, _ = ordinary.snapshot()
			require.Equal(t, []int64{accounts[0].ID}, ids)
		})
	}
}
