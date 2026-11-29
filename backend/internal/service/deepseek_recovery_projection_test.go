//go:build unit

package service

import (
	"crypto/sha256"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	coderws "github.com/coder/websocket"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestDeepseekWrappedImageIntent(t *testing.T) {
	for _, tc := range []struct {
		name, fields    string
		group, explicit bool
	}{
		{"native", `"response":{"tools":[{"type":"image_generation"}]}`, true, true},
		{"namespace", `"response":{"tools":[{"type":"namespace","name":"image_gen"}]}`, true, false},
		{"additional", `"response":{"input":[{"type":"additional_tools","tools":[{"type":"namespace","name":"image_gen"}]}]}`, true, false},
		{"native additional", `"input":[{"type":"additional_tools","tools":[{"type":"image_generation"}]}]`, true, true},
		{"nested native additional", `"input":"hello","response":{"input":[{"type":"additional_tools","tools":[{"type":"image_generation"}]}]}`, true, true},
		{"model", `"response":{"model":"GPT-IMAGE-2"}`, true, true},
		{"nested model with text model", `"model":"gpt-5","response":{"model":"GPT-IMAGE-2"}`, true, true},
		{"nested choice with auto", `"tool_choice":"auto","response":{"tool_choice":{"type":"namespace","name":"image_gen"}}`, true, true},
		{"choice", `"response":{"tool_choice":{"type":"namespace","name":"image_gen"}}`, true, true},
		{"escaped", `"respo\u006ese":{"tools":[{"type":"image_\u0067eneration"}]}`, true, true},
		{"both scopes inspected", `"response":{"model":"gpt-image-2","tools":[{"type":"image_generation"}],"tool_choice":"image_generation","input":[{"type":"additional_tools","tools":[{"type":"image_generation"}]}]},"model":"gpt-5","tools":[],"tool_choice":null,"input":[]`, true, true},
		{"nested model", `"tools":[],"response":{"model":"gpt-image-2","tools":[{"type":"function"}]}`, true, true},
		{"first envelope wins", `"response":null,"response":{"model":"gpt-image-2"}`, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"type":"response.create",` + tc.fields + `}`)
			require.Equal(t, tc.group, IsImageGenerationIntentForPlatformValidated(openAIResponsesEndpoint, "", body, PlatformOpenAI))
			require.Equal(t, tc.explicit, IsExplicitImageGenerationIntent(openAIResponsesEndpoint, "", body))
			if tc.name != "first envelope wins" { // A decoded map no longer carries duplicate keys.
				var decoded map[string]any
				require.NoError(t, decodeOpenAIJSONUseNumber(body, &decoded))
				require.Equal(t, tc.group, IsImageGenerationIntentMap(openAIResponsesEndpoint, "", decoded))
			}
		})
	}
}

func TestDeepseekWSBridgeWrappedImagePermission(t *testing.T) {
	account := passthroughLifecycleAccount()
	account.Extra["openai_apikey_responses_websockets_v2_mode"] = OpenAIWSIngressModeHTTPBridge
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), newStagedPassthroughConn())
	up := &httpUpstreamRecorder{resp: newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, `{"error":{"message":"unexpected write"}}`)}
	svc.httpUpstream = up
	server, done := startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
		c.Set("api_key", &APIKey{ID: 7, Group: &Group{AllowImageGeneration: false}})
		return nil
	})
	defer server.Close()
	client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5","input":"draw","response":{"tools":[{"type":"image_generation"}]}}`)
	defer func() { _ = client.CloseNow() }()
	select {
	case err := <-done:
		var denied *OpenAIWSClientCloseError
		require.ErrorAs(t, err, &denied)
		require.Equal(t, coderws.StatusPolicyViolation, denied.StatusCode())
		require.Equal(t, ImageGenerationPermissionMessage(), denied.Reason())
		require.Empty(t, up.requests)
	case <-time.After(3 * time.Second):
		t.Fatal("expected group permission refusal before any upstream write")
	}
}

func TestDeepseekWSRecoveryControlsAreRootOnly(t *testing.T) {
	const canonical = `{"instructions":null,"parallel_tool_calls":null,"tool_choice":null,"tools":[true,[]]}`
	digest := sha256.Sum256([]byte(canonical))
	for _, raw := range []string{`{"tools":[]}`, `{"tools":[],"response":{"tools":[{"type":"custom"}],"parallel_tool_calls":true,"tool_choice":"auto","instructions":"nested"}}`} {
		require.Equal(t, digest, openAI409ControlsDigest([]byte(raw)))
	}
	require.NotEqual(t, digest, openAI409ControlsDigest([]byte(`{"tools":[{"type":"custom"}]}`)))
	require.NotEqual(t, digest, openAI409ControlsDigest([]byte(`{"tools":[],"parallel_tool_calls":true}`)))
}

const deepseekRecoveryCatalog = `{"type":"additional_tools","id":"at_12345678-1234-5678-9abc-123456789abc","tools":[{"type":"deepseek_web_search"},{"type":"function","name":"keep","parameters":{"type":"object"}}]}`
const deepseekRecoveryNamespace = `{"type":"namespace","name":"catalog","tools":[{"type":"function","name":"lookup","parameters":{"type":"object"}}]}`
const deepseekRecoveryTerminal = `{"type":"response.completed","response":{"id":"resp_ok","status":"completed","model":"gpt-5","output":[],"usage":{"input_tokens":1,"output_tokens":1}}}`

func TestDeepseekHTTPRecoveryCatalog(t *testing.T) {
	for _, account := range []*Account{structuredInputRetryTestAccount(), newOpenAIOAuthNamespaceTestAccount()} {
		for _, mode := range []string{"rebuilt", "protected", "rebuilt Lite", "protected Lite", "native compaction"} {
			t.Run(account.Type+"/"+mode, func(t *testing.T) {
				lite := strings.HasSuffix(mode, "Lite")
				compact := mode == "native compaction"
				protected := strings.HasPrefix(mode, "protected") || compact
				up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader("data: " + deepseekRecoveryTerminal + "\n\n"))}}
				svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up,
					settingService: NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)}
				svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = protected
				fields := `"previous_response_id":"resp_old",`
				firstItem := `{"role":"user","content":"continue"}`
				if protected {
					fields = `"response":{"tools":[{"type":"deepseek_read_url"}],"metadata":{"keep":true}},`
					firstItem = `{"type":"agent_message","author":"parent","recipient":"worker","encrypted_content":"fixture-agent"}`
				}
				raw := []byte(`{"model":"gpt-5","store":false,` + fields + `"tools":[{"type":"deepseek_web_search"}],"input":[` + firstItem + `,` + deepseekRecoveryCatalog + `]}`)
				c, _ := newTurnStateTestContext(t, 7, "fixture")
				c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
				if lite {
					c.Request.Header.Set(responsesLiteHeader, "true")
					var err error
					raw, err = sjson.SetRawBytes(raw, "tools.-1", []byte(deepseekRecoveryNamespace))
					require.NoError(t, err)
				}
				if compact {
					MarkOpenAINativeCompactionV2(c)
					var err error
					raw, err = sjson.SetBytes(raw, "stream", true)
					require.NoError(t, err)
					raw, err = sjson.SetRawBytes(raw, "input.-1", []byte(`{"type":"compaction_trigger"}`))
					require.NoError(t, err)
				}
				ctx := svc.WithOpenAIAgentMessageRecovery(t.Context(), c, raw, "fixture", "gpt-5")
				if !protected {
					next, rebuilt, changed, err := svc.TryRebuildOpenAI409History(ctx, c, raw, "fixture", "gpt-5", openAIAgentRecoveryError("owner_unavailable"))
					require.NoError(t, err)
					require.True(t, changed)
					ctx, raw = next, rebuilt
				}
				_, err := svc.Forward(ctx, c, account, raw)
				require.NoError(t, err)
				require.Len(t, up.requests, 1)
				require.NotContains(t, string(up.lastBody), "deepseek_")
				if compact {
					require.True(t, compactionTriggerIsLastInputItem(up.lastBody))
					require.Contains(t, up.lastReq.Header.Get("x-codex-beta-features"), openAIRemoteCompactionV2Feature)
					require.True(t, strings.HasSuffix(up.lastReq.URL.Path, "/responses"), up.lastReq.URL.Path)
				}
				if lite {
					require.Equal(t, gjson.False, gjson.GetBytes(up.lastBody, "parallel_tool_calls").Type)
					require.Contains(t, string(up.lastBody), "lookup")
				}
				if !lite || account.IsOpenAIOAuthLike() {
					require.False(t, gjson.GetBytes(up.lastBody, "tools").Exists())
				}
				catalog := gjson.GetBytes(up.lastBody, `input.#(type=="additional_tools")`)
				require.Equal(t, "at_12345678-1234-5678-9abc-123456789abc", catalog.Get("id").Str)
				require.Equal(t, "keep", catalog.Get("tools.0.name").Str)
				if lite && account.IsOpenAIOAuthLike() {
					require.JSONEq(t, deepseekRecoveryNamespace, catalog.Get("tools.1").Raw)
				}
				if protected {
					require.JSONEq(t, firstItem, gjson.GetBytes(up.lastBody, "input.0").Raw)
					require.True(t, gjson.GetBytes(up.lastBody, "response.metadata.keep").Bool())
				}
			})
		}
	}
}

func TestDeepseekWSRecoveryAdditionalToolIDs(t *testing.T) {
	source := []byte(`{"type":"response.create","model":"gpt-5","input":[{"role":"user","content":"continue"},` + deepseekRecoveryCatalog + `]}`)
	_, wire := runDeepseekWSBridgeRecovery(t, newOpenAIOAuthNamespaceTestAccount(), source)
	catalog := gjson.GetBytes(wire, `input.#(type=="additional_tools")`)
	require.Equal(t, "at_12345678123456789abc123456789abc", catalog.Get("id").Str)
	require.Equal(t, "keep", catalog.Get("tools.0.name").Str)
}

func TestDeepseekProtectedHTTPLiteInvalidControl(t *testing.T) {
	account := newOpenAIOAuthNamespaceTestAccount()
	up := &httpUpstreamRecorder{}
	svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up}
	svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
	c, rec := newTurnStateTestContext(t, 7, "fixture")
	c.Request.Header.Set(responsesLiteHeader, "true")
	raw := []byte(`{"model":"gpt-5","input":[{"type":"agent_message","encrypted_content":"fixture-agent"}],"parallel_tool_calls":"yes","tools":[{"type":"deepseek_web_search"}]}`)
	ctx := svc.WithOpenAIAgentMessageRecovery(t.Context(), c, raw, "fixture", "gpt-5")
	require.True(t, openAIAgentRecoveryPreservesHistory(ctx))
	_, err := svc.Forward(ctx, c, account, raw)
	require.Error(t, err)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Equal(t, "parallel_tool_calls", gjson.Get(rec.Body.String(), "error.param").Str)
	require.Empty(t, up.requests)
}

func TestDeepseekWSPassthroughRecoveryCatalog(t *testing.T) {
	for _, typ := range []string{AccountTypeAPIKey, AccountTypeOAuth} {
		for _, mode := range []string{"lite", "lite reconnect", "reconnect changed controls", "protected", "protected lite"} {
			t.Run(typ+"/"+mode, func(t *testing.T) {
				cfg := passthroughLifecycleConfig()
				cfg.Gateway.OpenAIWS.OAuthEnabled = true
				protected := strings.HasPrefix(mode, "protected")
				cfg.Gateway.DisableEncryptedAgentOwnerBinding = protected
				up := newStagedPassthroughConn()
				svc := newPassthroughLifecycleService(cfg, up)
				account := passthroughLifecycleAccount()
				account.Type = typ
				if account.IsOpenAIOAuthLike() {
					account.Credentials = openAIWSQuotaTestCredentials(typ, "")
					account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModePassthrough}
				}
				firstItem := `{"role":"user","content":"continue"}`
				control := `"parallel_tool_calls":true,"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`
				if protected {
					firstItem = `{"type":"agent_message","author":"parent","recipient":"worker","encrypted_content":"fixture-agent"}`
					if mode == "protected" {
						control = `"response":{"tools":[{"type":"deepseek_read_url"}]}`
					}
				}
				raw := []byte(`{"type":"response.create","model":"gpt-5","store":false,"input":[` + firstItem + `,` + deepseekRecoveryCatalog + `],"tools":[{"type":"deepseek_web_search"}],` + control + `}`)
				if mode != "protected" {
					var err error
					raw, err = sjson.SetRawBytes(raw, "tools.-1", []byte(deepseekRecoveryNamespace))
					require.NoError(t, err)
				}
				ctx := t.Context()
				setPrincipal := func(c *gin.Context) *OpenAIWSIngressHooks {
					c.Set("api_key", &APIKey{ID: 7, UserID: 8, AllowLongContext: true})
					SetOpenAIWSRecoveryPrincipal(c, 8, 7)
					return nil
				}
				c, _ := newDeepseekToolsTestContext(http.MethodGet, "/v1/responses", nil)
				setPrincipal(c)
				if mode == "lite reconnect" || mode == "reconnect changed controls" {
					svc.settingService = NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)
					next, rebuilt, changed, err := svc.RebuildOpenAIWSUnsentTurn(ctx, c, raw, "fixture", "gpt-5")
					require.NoError(t, err)
					require.True(t, changed)
					ctx, raw = next, rebuilt
					if mode == "reconnect changed controls" {
						raw, err = sjson.SetBytes(raw, "tools.0.type", "deepseek_read_url")
						require.NoError(t, err)
					}
				} else if protected {
					ctx = svc.WithOpenAIWSAgentRecovery(ctx, c, raw, "fixture", "gpt-5")
				}
				server, done := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, setPrincipal)
				defer server.Close()
				client := dialPassthroughLifecycleClientWithPayload(t, server, string(raw))
				defer func() { _ = client.CloseNow() }()
				if mode == "reconnect changed controls" {
					select {
					case err := <-done:
						var refusal *OpenAIAgentRecoveryError
						require.ErrorAs(t, err, &refusal)
						require.Equal(t, "wire_changed", refusal.Reason)
						require.Empty(t, up.writes)
					case <-time.After(3 * time.Second):
						t.Fatal("expected refusal before first upstream write")
					}
					return
				}
				var wire []byte
				select {
				case err := <-done:
					t.Fatalf("passthrough ended before first upstream write: %v", err)
				case wire = <-up.writes:
				case <-time.After(3 * time.Second):
					t.Fatal("missing first upstream write")
				}
				require.NotContains(t, string(wire), "deepseek_")
				catalog := gjson.GetBytes(wire, `input.#(type=="additional_tools")`)
				require.Equal(t, "keep", catalog.Get("tools.0.name").Str)
				if account.IsOpenAIOAuthLike() {
					require.Equal(t, "at_12345678123456789abc123456789abc", catalog.Get("id").Str)
				}
				if account.IsOpenAIOAuthLike() && mode != "protected" {
					require.JSONEq(t, deepseekRecoveryNamespace, catalog.Get("tools.1").Raw)
					require.False(t, gjson.GetBytes(wire, "tools").Exists())
				}
				if protected {
					require.JSONEq(t, firstItem, gjson.GetBytes(wire, "input.0").Raw)
				} else {
					require.Equal(t, gjson.False, gjson.GetBytes(wire, "parallel_tool_calls").Type)
				}
				up.Send(deepseekRecoveryTerminal)
				event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				require.Equal(t, "response.completed", gjson.GetBytes(event, "type").Str)
			})
		}
	}
}

func TestDeepseekOAuthLiteFirstFrameCompactionOrder(t *testing.T) {
	cfg := passthroughLifecycleConfig()
	cfg.Gateway.OpenAIWS.OAuthEnabled = true
	up := newStagedPassthroughConn()
	svc := newPassthroughLifecycleService(cfg, up)
	account := newOpenAIOAuthNamespaceTestAccount()
	account.Extra = map[string]any{"openai_oauth_responses_websockets_v2_mode": OpenAIWSIngressModePassthrough}
	server, _ := startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, account, nil)
	defer server.Close()
	const payload = `{"type":"response.create","model":"gpt-5","input":[{"role":"user","content":"compact"},{"type":"compaction_trigger"}],"tools":[{"type":"deepseek_web_search"},` + deepseekRecoveryNamespace + `],"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}}`
	client := dialPassthroughLifecycleClientWithPayload(t, server, payload)
	defer func() { _ = client.CloseNow() }()
	wire := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
	require.Equal(t, "additional_tools", gjson.GetBytes(wire, "input.1.type").Str)
	require.JSONEq(t, deepseekRecoveryNamespace, gjson.GetBytes(wire, "input.1.tools.0").Raw)
	require.True(t, compactionTriggerIsLastInputItem(wire))
	require.NotContains(t, string(wire), "deepseek_")
}
