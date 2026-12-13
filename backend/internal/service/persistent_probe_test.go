package service

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const probeFixtureModel = "gpt-6.2-sol"
const persistentRejection = `Unsupported value: 'disabled' is not supported with the 'gpt-6.2-sol' model. Supported values are: 'none', 'low', 'medium', 'high', 'xhigh', and 'max'.`

func TestPersistentProbeWireAndVerdicts(t *testing.T) {
	apiError := `{"error":{"param":"reasoning.effort","message":"` + persistentRejection + `"}}`
	failEvent := `data: {"type":"response.failed","response":` + apiError + `}` + "\n\n"
	completed := strings.ReplaceAll(stateProbeCompletedStream, "gpt-6-astra", probeFixtureModel)
	for _, tc := range []struct {
		name       string
		status     int
		body, want string
	}{
		{"completed", 200, completed, "accepted"}, {"unsupported", 400, apiError, "rejected"}, {"curly quotes", 422, strings.NewReplacer("'disabled'", "‘disabled’", "'gpt-6.2-sol'", "‘gpt-6.2-sol’").Replace(apiError), "rejected"},
		{"stream rejected", 200, failEvent, "rejected"}, {"flat stream error", 200, `data: {"type":"error","param":"reasoning.effort","message":"` + persistentRejection + `"}` + "\n\n", "rejected"},
		{"this model with param", 400, strings.ReplaceAll(apiError, "the 'gpt-6.2-sol' model", "this model"), "rejected"},
		{"this model without param", 400, strings.ReplaceAll(strings.ReplaceAll(apiError, "the 'gpt-6.2-sol' model", "this model"), "reasoning.effort", ""), "inconclusive"},
		{"other field", 400, strings.ReplaceAll(apiError, "reasoning.effort", "verbosity"), "inconclusive"}, {"other model", 400, strings.ReplaceAll(apiError, probeFixtureModel, "gpt-5.6-luna"), "inconclusive"},
		{"auth", 401, apiError, "inconclusive"}, {"rate limit", 429, apiError, "inconclusive"}, {"upstream outage", 503, apiError, "inconclusive"}, {"unknown model", 400, `{"error":{"message":"Model not found"}}`, "inconclusive"},
		{"partial", 200, "data: [DONE]\n\n", "inconclusive"}, {"truncated rejection", 200, strings.TrimSpace(failEvent), "inconclusive"}, {"truncated success", 200, strings.TrimSpace(completed), "inconclusive"},
		{"quoted in output", 200, `data: {"type":"response.output_text.delta","delta":"` + persistentRejection + `"}` + "\n\n" + completed, "accepted"}, {"other completed model", 200, stateProbeCompletedStream, "inconclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			up := &stateProbeUpstream{replies: []stateProbeReply{{status: tc.status, body: tc.body}}}
			a := stateProbeAccount()
			svc := AccountTestService{accountRepo: &stateProbeAccountRepo{account: a}, openaiGatewayService: &OpenAIGatewayService{httpUpstream: up}}
			got, err := svc.ProbePersistent(t.Context(), a.ID, probeFixtureModel)
			require.NoError(t, err)
			require.Equal(t, tc.want, got.Verdict)
			require.Equal(t, probeFixtureModel, got.Model)
			require.Equal(t, tc.status, got.HTTPStatus)
			require.Len(t, up.calls, 1)
			var wire struct {
				Model         string
				Reasoning     struct{ Effort string }
				Stream, Store bool
			}
			require.NoError(t, json.Unmarshal([]byte(up.calls[0].body), &wire))
			require.Equal(t, probeFixtureModel, wire.Model)
			require.Equal(t, "disabled", wire.Reasoning.Effort)
			require.True(t, wire.Stream)
			require.False(t, wire.Store)
			require.Empty(t, up.calls[0].header.Get("Cookie"))
			require.Empty(t, up.calls[0].header.Get(openAICodexTurnStateHeader))
			require.NotEmpty(t, up.calls[0].header.Get("Authorization"))
		})
	}
}

func TestPersistentProbeSkipsIneligibleTargets(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
		edit         func(*Account)
	}{
		{"non OAuth", "unsupported_account", func(a *Account) { a.Type = AccountTypeAPIKey }},
		{"not allowed", "model_scope", func(a *Account) {
			a.Credentials["model_mapping"] = map[string]any{"some-other-model": "gpt-5.6-luna"}
		}},
		{"missing proxy", "proxy", func(a *Account) { id := int64(8); a.ProxyID = &id }},
		{"no credentials", "auth", func(a *Account) { delete(a.Credentials, "access_token") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := stateProbeAccount()
			tc.edit(a)
			up := &stateProbeUpstream{}
			svc := OpenAIGatewayService{httpUpstream: up}
			res := svc.probePersistent(context.Background(), a, probeFixtureModel)
			require.Equal(t, "inconclusive", res.Verdict)
			require.Equal(t, tc.reason, res.Reason)
			require.Empty(t, up.calls)
		})
	}
}

func TestPersistentProbeSharesAccountProbeGuard(t *testing.T) {
	a := stateProbeAccount()
	up := &stateProbeUpstream{replies: []stateProbeReply{{status: http.StatusTooManyRequests}}}
	svc := AccountTestService{accountRepo: &stateProbeAccountRepo{account: a}, openaiGatewayService: &OpenAIGatewayService{httpUpstream: up}}
	release, ok := svc.beginOpenAICodexStateProbe(a.ID)
	require.True(t, ok)
	_, err := svc.ProbePersistent(t.Context(), a.ID, probeFixtureModel)
	require.ErrorIs(t, err, ErrOpenAICodexStateProbeBusy)
	require.Empty(t, up.calls)
	release()
	_, err = svc.ProbePersistent(t.Context(), a.ID, probeFixtureModel)
	require.NoError(t, err)
	require.Len(t, up.calls, 1)
}

func TestPersistentProbeUsesEffectiveModelForWireAndRejection(t *testing.T) {
	for _, tc := range []struct{ mapped, wire string }{
		{"gpt-6.2-sol", "gpt-6.2-sol"}, {"gpt-6.3-astra", "gpt-6.3-astra"},
		{"future-reasoner", "future-reasoner"},
		// The normal gateway canonicalizes unrecognized Codex aliases to this ID.
		{"future-codex-model", "gpt-5.3-codex"},
	} {
		t.Run(tc.mapped, func(t *testing.T) {
			a := stateProbeAccount()
			a.Credentials["model_mapping"] = map[string]any{"test-alias": tc.mapped}
			up := &stateProbeUpstream{replies: []stateProbeReply{{status: 400, body: `{"error":{"message":"Unsupported value: 'disabled' is not supported with the '` + tc.wire + `' model."}}`}}}
			svc := OpenAIGatewayService{httpUpstream: up}
			res := svc.probePersistent(t.Context(), a, "test-alias")
			require.Equal(t, "rejected", res.Verdict)
			require.Equal(t, tc.wire, res.Model)
			require.Len(t, up.calls, 1)
			var wire struct{ Model string }
			require.NoError(t, json.Unmarshal([]byte(up.calls[0].body), &wire))
			require.Equal(t, tc.wire, wire.Model)
		})
	}
}
