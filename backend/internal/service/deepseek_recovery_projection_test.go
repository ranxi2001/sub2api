//go:build unit

package service

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const deepseekRecoveryTerminal = `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","model":"gpt-5","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`
const responsesLiteFrameMarker = `"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
const deepseekLegacyMixed = `"messages":[{"role":"user","content":"hello"}],"tools":[{"type":"deepseek_web_search"},{"type":"function","function":{"name":"lookup"}}]`

func TestDeepseekHTTPRecoveryCatalog(t *testing.T) {
	for _, account := range []*Account{structuredInputRetryTestAccount(), newOpenAIOAuthNamespaceTestAccount()} {
		for _, mode := range []string{"permitted", "source changed", "frozen root", "frozen additional", "protected envelope", "legacy Lite"} {
			t.Run(account.Type+"/"+mode, func(t *testing.T) {
				up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + deepseekRecoveryTerminal + "\n\n"))}}
				svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up, settingService: NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)}
				c, rec := newTurnStateTestContext(t, 7, "fixture")
				ctx := t.Context()
				raw := []byte(`{"model":"gpt-5","previous_response_id":"resp_old","input":[{"role":"user","content":"continue"}],"tools":[{"type":"function","name":"look","parameters":{"type":"object"}}]}`)
				switch mode {
				case "legacy Lite":
					c.Request.Header.Set(responsesLiteHeader, "true")
					raw = []byte(`{"model":"gpt-5",` + deepseekLegacyMixed + `}`)
				case "protected envelope":
					svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
					raw = []byte(`{"model":"gpt-5","input":[{"type":"agent_message","encrypted_content":"fixture-agent"}],"response":{"tools":[{"type":"deepseek_read_url"}]}}`)
					ctx = svc.WithOpenAIAgentMessageRecovery(ctx, c, raw, "fixture", "gpt-5")
				default:
					if mode == "frozen root" {
						raw, _ = sjson.SetBytes(raw, "tools.0.type", "deepseek_read_url")
					}
					if mode == "frozen additional" {
						raw, _ = sjson.SetRawBytes(raw, "input.-1", []byte(`{"type":"additional_tools","tools":[{"type":"namespace","children":[{"type":"deepseek_web_search"}]}]}`))
					}
					ctx = svc.WithOpenAIAgentMessageRecovery(ctx, c, raw, "fixture", "gpt-5")
					var changed bool
					var err error
					ctx, raw, changed, err = svc.TryRebuildOpenAI409History(ctx, c, raw, "fixture", "gpt-5", openAIAgentRecoveryError("owner_unavailable"))
					require.NoError(t, err)
					require.True(t, changed)
					if mode == "source changed" {
						raw, _ = sjson.SetBytes(raw, "tools.0.name", "changed")
					}
				}
				result, err := svc.Forward(ctx, c, account, raw)
				if mode == "permitted" {
					require.NoError(t, err)
					require.Len(t, up.requests, 1)
					require.Equal(t, "look", gjson.GetBytes(up.lastBody, "tools.0.name").Str)
					require.Contains(t, string(up.lastBody), "continue")
					return
				}
				require.Error(t, err)
				require.Nil(t, result)
				require.Empty(t, up.requests)
				if mode == "source changed" {
					var refusal *OpenAIAgentRecoveryError
					require.ErrorAs(t, err, &refusal)
					require.Equal(t, "wire_changed", refusal.Reason)
				} else {
					require.Equal(t, http.StatusBadRequest, rec.Code)
					require.Contains(t, rec.Body.String(), "native")
				}
			})
		}
	}
}

func deepseekLiteWSFixture(t *testing.T, mode, accountType string) (*OpenAIGatewayService, *Account, *stagedPassthroughConn) {
	t.Helper()
	up := newStagedPassthroughConn()
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	svc := newPassthroughLifecycleService(cfg, up)
	if mode == OpenAIWSIngressModeCtxPool {
		svc.openaiWSPool = newOpenAIWSConnPool(cfg)
		svc.openaiWSPool.setClientDialerForTest(&stagedPassthroughDialer{conn: &ingressDrainTestConn{up}})
		t.Cleanup(svc.openaiWSPool.Close)
	}
	account := passthroughLifecycleAccount()
	account.Extra["openai_apikey_responses_websockets_v2_mode"] = mode
	if accountType == AccountTypeOAuth {
		account = newOpenAIOAuthNamespaceTestAccount()
		account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": mode}
	}
	return svc, account, up
}

func TestDeepseekWSRefusesCatalogBeforeWrite(t *testing.T) {
	for _, typ := range []string{AccountTypeAPIKey, AccountTypeOAuth} {
		for _, mode := range []string{OpenAIWSIngressModePassthrough, OpenAIWSIngressModeCtxPool} {
			for _, legacy := range []bool{false, true} {
				svc, account, up := deepseekLiteWSFixture(t, mode, typ)
				svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
				fields := `"input":[{"type":"agent_message","encrypted_content":"fixture-agent"}],"tools":[{"type":"deepseek_read_url"}]`
				if legacy {
					fields = responsesLiteFrameMarker + "," + deepseekLegacyMixed
				}
				raw := []byte(`{"type":"response.create","model":"gpt-5",` + fields + `}`)
				c, _ := newTurnStateTestContext(t, 7, "fixture")
				ctx := svc.WithOpenAIWSAgentRecovery(t.Context(), c, raw, "fixture", "gpt-5")
				server, done := startPassthroughLifecycleServer(t, ctx, svc, account)
				client := dialPassthroughLifecycleClientWithPayload(t, server, string(raw))
				select {
				case err := <-done:
					var closed *OpenAIWSClientCloseError
					require.ErrorAs(t, err, &closed)
					require.Equal(t, coderws.StatusPolicyViolation, closed.StatusCode())
					require.Contains(t, closed.Reason(), "native")
					require.Empty(t, up.writes)
				case <-time.After(3 * time.Second):
					t.Fatal("missing policy refusal", typ, mode, legacy)
				}
				_ = client.CloseNow()
				server.Close()
			}
		}
	}
}

func TestDeepseekWSInheritedCatalog(t *testing.T) {
	svc, account, up := deepseekLiteWSFixture(t, OpenAIWSIngressModePassthrough, AccountTypeAPIKey)
	svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
	c, _ := newTurnStateTestContext(t, 7, "fixture")
	ctx := svc.WithOpenAIWSAgentRecovery(t.Context(), c, nil, "fixture", "gpt-5")
	server, done := startPassthroughLifecycleServer(t, ctx, svc, account)
	defer server.Close()
	client := dialPassthroughLifecycleClient(t, server)
	defer func() { _ = client.CloseNow() }()
	requirePassthroughUpstreamWrite(t, up, 3*time.Second)
	up.Send(deepseekRecoveryTerminal)
	_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
	require.NoError(t, err)
	require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(`{"type":"session.update","session":{"tools":[{"type":"namespace","name":"keep","children":[{"type":"deepseek_read_url"},{"type":"function","name":"lookup"}]}]}}`)))
	wire := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
	require.JSONEq(t, `[{"type":"namespace","name":"keep","children":[{"type":"function","name":"lookup"}]}]`, gjson.GetBytes(wire, "session.tools").Raw)
	require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5","input":[{"type":"agent_message","encrypted_content":"opaque"}]}`)))
	_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
	var clientClose coderws.CloseError
	require.ErrorAs(t, err, &clientClose)
	require.Equal(t, coderws.StatusPolicyViolation, clientClose.Code)
	select {
	case err := <-done:
		var closed *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &closed)
		require.Equal(t, coderws.StatusPolicyViolation, closed.StatusCode())
		require.Contains(t, closed.Reason(), "protected recovery")
		require.Empty(t, up.writes)
	case <-time.After(3 * time.Second):
		t.Fatal("missing inherited catalog refusal")
	}
}

func TestOpenAIImageToolProductionScopes(t *testing.T) {
	const tool = `[{"type":"image_generation","model":"gpt-image-1","size":"1024x1024"}]`
	for _, tc := range []struct{ fields, billing, size string }{
		{`"response":{"tools":` + tool + `}`, "gpt-5", ""},
		{`"tools":` + tool, "gpt-image-1", "1024x1024"},
	} {
		body := []byte(`{"model":"gpt-5",` + tc.fields + `}`)
		var decoded map[string]any
		require.NoError(t, decodeOpenAIJSONUseNumber(body, &decoded))
		fromBytes, err := resolveOpenAIResponsesImageBillingConfigDetailedFromBody(body, "fallback")
		require.NoError(t, err)
		fromMap, err := resolveOpenAIResponsesImageBillingConfigDetailed(decoded, "fallback")
		require.NoError(t, err)
		require.Equal(t, fromMap, fromBytes)
		require.Equal(t, tc.billing, fromBytes.Model)
		require.Equal(t, tc.size, fromBytes.InputSize)
	}
}
