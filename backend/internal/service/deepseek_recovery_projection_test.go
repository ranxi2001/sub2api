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

const responsesLiteFrameMarker = `"client_metadata":{"ws_request_header_x_openai_internal_codex_responses_lite":"true"}`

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

func TestDeepseekLiteLegacyPromptOnWire(t *testing.T) {
	for _, tc := range []struct{ name, fields, wantInput string }{
		{"string", `"prompt":"  legacy text  "`, "  legacy text  "},
		{"null input", `"input":null,"prompt":"legacy text"`, "legacy text"},
		{"native input wins", `"input":"native","prompt":"legacy"`, "native"},
		{"messages take precedence", `"messages":[{"role":"user","content":"message"}],"prompt":"legacy"`, "message"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, up := deepseekLiteWSFixture(t, OpenAIWSIngressModePassthrough, AccountTypeOAuth)
			server, _ := startPassthroughLifecycleServer(t, t.Context(), svc, account)
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5",`+responsesLiteFrameMarker+`,`+tc.fields+`,"tools":[{"type":"deepseek_web_search"},`+deepseekRecoveryNamespace+`]}`)
			defer func() { _ = client.CloseNow() }()
			wire := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
			input := gjson.GetBytes(wire, "input").Array()
			require.Len(t, input, 2)
			require.Equal(t, "user", input[0].Get("role").Str)
			require.Equal(t, tc.wantInput, input[0].Get("content").Str)
			require.Equal(t, "additional_tools", input[1].Get("type").Str)
			require.JSONEq(t, deepseekRecoveryNamespace, input[1].Get("tools.0").Raw)
			require.False(t, gjson.GetBytes(wire, "prompt").Exists())
			require.NotContains(t, string(wire), "deepseek_web_search")
		})
	}
}

// Ingress preserves non-string values for the existing upstream-specific validation.
func TestDeepseekLiteNonStringPrompt(t *testing.T) {
	for _, prompt := range []string{`{"id":"pmpt_1"}`, `["legacy"]`, `42`, `null`} {
		body := []byte(`{"prompt":` + prompt + `,"tools":[` + deepseekRecoveryNamespace + `]}`)
		wire, _, err := normalizeOpenAIResponsesLiteToolsPayload(body)
		require.NoError(t, err)
		require.JSONEq(t, prompt, gjson.GetBytes(wire, "prompt").Raw)
		require.Len(t, gjson.GetBytes(wire, "input").Array(), 1)
	}
}

func TestDeepseekLegacyMixedTools(t *testing.T) {
	const custom = `{"type":"custom","name":"patch","format":{"type":"text"}}`
	const search = `{"type":"tool_search","execution":"client"}`
	const flat = `{"type":"function","name":"flat","defer_loading":true}`
	const chat = `{"type":"function","function":{"name":"weather","parameters":{"type":"object"}}}`
	const converted = `{"type":"function","name":"weather","parameters":{"type":"object"},"strict":false}`
	const legacy = `{"type":"function","name":"older","strict":true}`
	const fields = `"model":"gpt-5","messages":[{"role":"user","content":"hello"}],"tools":[` +
		custom + `,` + chat + `,` + deepseekRecoveryNamespace + `,` + flat + `,` + search + `],"functions":[{"name":"older","strict":true}]`

	t.Run("legacy Responses", func(t *testing.T) {
		body, _, err := normalizeOpenAIResponsesLegacyIngress([]byte(`{` + fields + `}`))
		require.NoError(t, err)
		require.Equal(t, "hello", gjson.GetBytes(body, "input.0.content").Str)
		require.JSONEq(t, `[`+custom+`,`+converted+`,`+deepseekRecoveryNamespace+`,`+flat+`,`+search+`,`+legacy+`]`, gjson.GetBytes(body, "tools").Raw)
		require.False(t, gjson.GetBytes(body, "functions").Exists())
	})
	t.Run("string custom tool", func(t *testing.T) {
		body, _, err := normalizeOpenAIResponsesLegacyIngress([]byte(`{"messages":[{"role":"user","content":"hello"}],"tools":["patch",` + chat + `]}`))
		require.NoError(t, err)
		require.JSONEq(t, `["patch",`+converted+`]`, gjson.GetBytes(body, "tools").Raw)
	})
	for _, transport := range []string{"HTTP Lite", "WS Lite"} {
		t.Run(transport, func(t *testing.T) {
			var wire []byte
			if transport == "HTTP Lite" {
				up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader("data: " + deepseekRecoveryTerminal + "\n\n"))}}
				svc := newOpenAIImageGenerationControlTestService(up)
				c, _ := newOpenAIImageGenerationControlTestContext(true, "codex_cli_rs/0.98.0")
				c.Request.Header.Set(responsesLiteHeader, "true")
				account := newOpenAIOAuthNamespaceTestAccount()
				account.GroupIDs = []int64{*getAPIKeyFromContext(c).GroupID}
				_, err := svc.Forward(t.Context(), c, account, []byte(`{`+fields+`}`))
				require.NoError(t, err)
				wire = up.lastBody
			} else {
				svc, account, up := deepseekLiteWSFixture(t, OpenAIWSIngressModePassthrough, AccountTypeOAuth)
				server, _ := startPassthroughLifecycleServer(t, t.Context(), svc, account)
				defer server.Close()
				client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create",`+responsesLiteFrameMarker+`,`+fields+`}`)
				defer func() { _ = client.CloseNow() }()
				wire = requirePassthroughUpstreamWrite(t, up, 3*time.Second)
			}
			require.Equal(t, "hello", gjson.GetBytes(wire, "input.0.content").Str)
			require.JSONEq(t, deepseekRecoveryNamespace, gjson.GetBytes(wire, `input.#(type=="additional_tools").tools.0`).Raw)
			require.JSONEq(t, `[`+custom+`,`+converted+`,`+flat+`,`+search+`,`+legacy+`]`, gjson.GetBytes(wire, "tools").Raw)
		})
	}
}

func TestDeepseekCodexImageBridgeResponseTools(t *testing.T) {
	const imageTool = `{"type":"image_generation","model":"gpt-image-1","size":"1024x1024"}`
	const clientTool = `{"type":"function","name":"image_gen.imagegen"}`
	for _, tc := range []struct{ name, tool, field string }{
		{"native tools", imageTool, "tools"}, {"native input", imageTool, "input"},
		{"client tools", clientTool, "tools"}, {"client input", clientTool, "input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			catalog := `[` + tc.tool + `]`
			if tc.field == "input" {
				catalog = `[{"type":"additional_tools","tools":` + catalog + `}]`
			}
			svc, account, up := deepseekLiteWSFixture(t, OpenAIWSIngressModeCtxPool, AccountTypeAPIKey)
			svc.cfg.Gateway.CodexImageGenerationBridgeEnabled = true
			results := make(chan *OpenAIForwardResult, 1)
			server, done := startPassthroughLifecycleServerWithHooks(t, t.Context(), svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				c.Request.Header.Set("User-Agent", "codex_cli_rs/0.98.0")
				c.Set("api_key", &APIKey{ID: 7, Group: &Group{AllowImageGeneration: true}})
				return &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) { results <- result }}
			})
			defer server.Close()
			body := `{"type":"response.create","model":"gpt-5","input":"draw","response":{"` + tc.field + `":` + catalog + `}}`
			client := dialPassthroughLifecycleClientWithPayload(t, server, body)
			defer func() { _ = client.CloseNow() }()
			wire := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
			require.False(t, gjson.GetBytes(wire, `tools.#(type=="image_generation")`).Exists(), string(wire))
			require.JSONEq(t, catalog, gjson.GetBytes(wire, "response."+tc.field).Raw)
			if tc.tool == clientTool {
				require.NotContains(t, gjson.GetBytes(wire, "instructions").Str, codexImageGenerationBridgeMarker)
				return
			}
			require.Equal(t, "gpt-image-1", openAIImageRequestModel(WithOpenAIImageGenerationRequest(t.Context(), "gpt-5", []byte(body)), "gpt-5"))
			up.Send(strings.Replace(deepseekRecoveryTerminal, `"output":[]`, `"output":[{"type":"image_generation_call","id":"ig_1","result":"image"}]`, 1))
			select {
			case result := <-results:
				require.NotNil(t, result)
				require.Equal(t, 1, result.ImageCount)
				require.Equal(t, "gpt-image-1", result.BillingModel)
				require.Equal(t, "1024x1024", result.ImageInputSize)
				require.Equal(t, "1K", result.ImageSize)
			case err := <-done:
				t.Fatalf("connection ended before image billing: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("missing image billing result")
			}
		})
	}
}

func TestDeepseekImageOnlyModelNestedTool(t *testing.T) {
	const rootTools = `[{"type":"function","name":"keep"}]`
	for _, tc := range []struct{ path, model, size string }{
		{"input.0.tools.0", "gpt-image-1", "1024x1024"},
		{"response.tools.0", "gpt-image-1", "1024x1024"},
		{"response.input.0.tools.0", "gpt-image-1", "1024x1024"},
		{"input.0.tools.0", "", ""},
	} {
		t.Run(tc.path+"/"+tc.model, func(t *testing.T) {
			body := []byte(`{"model":"gpt-image-2","size":"1536x1024","quality":"high","tools":` + rootTools + `}`)
			if item, _, ok := strings.Cut(tc.path, ".tools.0"); ok && strings.HasSuffix(item, "input.0") {
				var err error
				body, err = sjson.SetBytes(body, item+".type", "additional_tools")
				require.NoError(t, err)
			}
			tool := map[string]any{"type": "image_generation", "model": tc.model}
			if tc.size != "" {
				tool["size"] = tc.size
			}
			body, err := sjson.SetBytes(body, tc.path, tool)
			require.NoError(t, err)
			wantModel := firstNonEmpty(tc.model, "gpt-image-2")
			wantSize := firstNonEmpty(tc.size, "1536x1024")
			ctx := WithOpenAIImageGenerationRequest(t.Context(), "gpt-image-2", body)
			require.Equal(t, wantModel, openAIImageRequestModel(ctx, "gpt-image-2"))
			up := &httpUpstreamRecorder{resp: newOpenAIRejectedFieldTestResponse(http.StatusOK,
				`{"id":"resp_image","output":[{"type":"image_generation_call","id":"ig_1","result":"image"}],"usage":{"input_tokens":1,"output_tokens":1}}`)}
			svc := newOpenAIImageGenerationControlTestService(up)
			c, _ := newOpenAIImageGenerationControlTestContext(true, "test-client")
			result, err := svc.Forward(ctx, c, newOpenAIImageGenerationControlTestAccount(), body)
			require.NoError(t, err)
			wire := gjson.ParseBytes(up.lastBody)
			require.JSONEq(t, rootTools, wire.Get("tools").Raw)
			require.Equal(t, openAIImagesResponsesMainModelValue(), wire.Get("model").Str)
			require.Equal(t, wantModel, wire.Get(tc.path+".model").Str)
			require.Equal(t, wantSize, wire.Get(tc.path+".size").Str)
			require.Equal(t, "high", wire.Get(tc.path+".quality").Str)
			require.False(t, wire.Get("size").Exists())
			require.False(t, wire.Get("quality").Exists())
			require.Equal(t, 1, result.ImageCount)
			require.Equal(t, wantModel, result.BillingModel)
			require.Equal(t, wantSize, result.ImageInputSize)
		})
	}
}

func TestDeepseekForwarderFrozenFirstTurn(t *testing.T) {
	for _, tc := range []struct{ mode, event string }{{OpenAIWSIngressModeHTTPBridge, "response.create"}, {OpenAIWSIngressModeCtxPool, ""}} {
		t.Run(tc.mode, func(t *testing.T) {
			account := passthroughLifecycleAccount()
			account.Extra["openai_apikey_responses_websockets_v2_mode"] = tc.mode
			up := newStagedPassthroughConn()
			svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), up)
			svc.settingService = NewSettingService(&contentModerationTestSettingRepo{values: map[string]string{SettingKeyOpenAI409OmitEncryptedHistoryEnabled: "true"}}, nil)
			httpUp := &httpUpstreamRecorder{resp: newOpenAIRejectedFieldTestResponse(http.StatusBadRequest, `{"error":{"message":"unexpected write"}}`)}
			svc.httpUpstream = httpUp
			svc.openaiWSPool = newOpenAIWSConnPool(svc.cfg)
			dialer := &openAIWSCaptureDialer{conn: &openAIWSCaptureConn{}}
			svc.openaiWSPool.setClientDialerForTest(dialer)
			defer svc.openaiWSPool.Close()
			source := []byte(`{"model":"gpt-5","input":"continue","instructions":"original"}`)
			if tc.event != "" {
				source, _ = sjson.SetBytes(source, "type", tc.event)
			}
			c, _ := newTurnStateTestContext(t, 7, "fixture")
			ctx, frozen, changed, err := svc.RebuildOpenAIWSUnsentTurn(t.Context(), c, source, "fixture", "gpt-5")
			require.NoError(t, err)
			require.True(t, changed)
			frame, err := sjson.SetBytes(frozen, "instructions", "changed")
			require.NoError(t, err)
			server, done := startPassthroughLifecycleServer(t, ctx, svc, account)
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, string(frame))
			defer func() { _ = client.CloseNow() }()
			select {
			case err := <-done:
				var refusal *OpenAIAgentRecoveryError
				require.ErrorAs(t, err, &refusal)
				require.Equal(t, "wire_changed", refusal.Reason)
				require.NotNil(t, refusal.diagnostic)
				require.Equal(t, "ws_first_projection_source", refusal.diagnostic.subreason)
				require.Empty(t, httpUp.requests)
				require.Zero(t, dialer.DialCount())
			case <-time.After(4 * time.Second):
				t.Fatal("expected changed first frame to be rejected before forwarding")
			}
		})
	}
}

func TestDeepseekImageDeclarationRoutingAndBilling(t *testing.T) {
	const tools = `[{"type":"image_generation","model":"gpt-image-1","size":"1024x1024"}]`
	const input = `[{"type":"message","tools":[{"type":"image_generation","model":"decoy"}]},{"type":"additional_tools","tools":` + tools + `}]`
	for _, tc := range []struct{ name, fields string }{
		{"root input", `"input":` + input},
		{"response tools", `"tools":[],"response":{"tools":` + tools + `}`},
		{"response input", `"input":"draw","response":{"input":` + input + `}`},
		{"response model and size", `"response":{"model":"gpt-image-1","size":"1024x1024"}`},
		{"tool defaults from response", `"input":[{"type":"additional_tools","tools":[{"type":"image_generation"}]}],"response":{"model":"gpt-image-1","size":"1024x1024"}`},
		{"root tool wins", `"tools":` + tools + `,"input":[{"type":"additional_tools","tools":[{"type":"image_generation","model":"gpt-image-2"}]}],"response":{"tools":[{"type":"image_generation","model":"gpt-image-2","size":"3840x2160"}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := []byte(`{"model":"gpt-5",` + tc.fields + `}`)
			ctx := WithOpenAIImageGenerationRequest(t.Context(), "gpt-5", body)
			account := imageRoutingAccount(1, map[string]any{"gpt-5": "gpt-5", "gpt-image-1": "gpt-image-1"})
			require.Equal(t, "gpt-image-1", openAIImageRequestModel(ctx, "gpt-5"))
			require.Empty(t, openAIImageRequestRejection(ctx, &account, "gpt-5"))
			setAccountModelRateLimitSnapshot(&account, "gpt-image-1", time.Now().Add(time.Hour), "fixture", time.Now())
			require.Equal(t, "image_model_rate_limited", openAIImageRequestRejection(ctx, &account, "gpt-5"))
			want := OpenAIResponsesImageBillingConfig{Model: "gpt-image-1", SizeTier: "1K", InputSize: "1024x1024"}
			cfg, err := resolveOpenAIResponsesImageBillingConfigDetailedFromBody(body, "gpt-5")
			require.NoError(t, err)
			require.Equal(t, want, cfg)
			var decoded map[string]any
			require.NoError(t, decodeOpenAIJSONUseNumber(body, &decoded))
			cfg, err = resolveOpenAIResponsesImageBillingConfigDetailed(decoded, "gpt-5")
			require.NoError(t, err)
			require.Equal(t, want, cfg)
		})
	}
}

func TestDeepseekImageBillingOnBridge(t *testing.T) {
	svc, account, _ := deepseekLiteWSFixture(t, OpenAIWSIngressModeHTTPBridge, AccountTypeAPIKey)
	terminal := strings.Replace(deepseekRecoveryTerminal, `"output":[]`, `"output":[{"type":"image_generation_call","id":"ig_1","result":"fixture-image"}]`, 1)
	svc.httpUpstream = &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + terminal + "\n\n"))}}
	results := make(chan *OpenAIForwardResult, 1)
	hooks := &OpenAIWSIngressHooks{AfterTurn: func(_ int, result *OpenAIForwardResult, _ error) { results <- result }}
	server, done := startPassthroughLifecycleServer(t, t.Context(), svc, account, hooks)
	defer server.Close()
	client := dialPassthroughLifecycleClientWithPayload(t, server, `{"type":"response.create","model":"gpt-5","input":[{"role":"user","content":"draw"},{"type":"additional_tools","tools":[{"type":"image_generation","model":"gpt-image-1","size":"1024x1024"}]}]}`)
	defer func() { _ = client.CloseNow() }()
	event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
	require.NoError(t, err)
	require.Equal(t, "response.completed", gjson.GetBytes(event, "type").Str)
	select {
	case result := <-results:
		require.NotNil(t, result)
		require.Equal(t, 1, result.ImageCount)
		require.Equal(t, "gpt-image-1", result.BillingModel)
		require.Equal(t, "1K", result.ImageSize)
		require.Equal(t, "1024x1024", result.ImageInputSize)
	case err := <-done:
		t.Fatalf("bridge ended before billing: %v", err)
	case <-time.After(3 * time.Second):
		t.Fatal("missing bridge billing result")
	}
}

func TestDeepseekProtectedLiteToolAliasRoundTrip(t *testing.T) {
	const source = `{"type":"response.create","model":"gpt-5","store":false,"stream":false,` + responsesLiteFrameMarker + `,"input":[{"type":"agent_message","encrypted_content":"fixture-agent"}],"tools":[{"type":"deepseek_web_search"},{"type":"namespace","name":"catalog","tools":[{"type":"function","name":"python"}]}]}`
	const call = `{"type":"function_call","name":"python__sub2api","call_id":"call_py","arguments":"{}"}`
	terminal := strings.Replace(deepseekRecoveryTerminal, `"output":[]`, `"output":[`+call+`]`, 1)
	checkWire := func(t *testing.T, wire []byte) {
		t.Helper()
		require.Equal(t, codexPythonToolAlias, gjson.GetBytes(wire, `input.#(type=="additional_tools").tools.0.tools.0.name`).Str)
		require.JSONEq(t, gjson.Get(source, "input.0").Raw, gjson.GetBytes(wire, "input.0").Raw)
		require.NotContains(t, string(wire), "deepseek_web_search")
	}
	t.Run("http", func(t *testing.T) {
		up := &httpUpstreamRecorder{resp: &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader("data: " + terminal + "\n\n"))}}
		svc := &OpenAIGatewayService{cfg: structuredInputRetryTestConfig(), httpUpstream: up}
		svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
		c, rec := newTurnStateTestContext(t, 7, "fixture")
		c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
		c.Request.Header.Set(responsesLiteHeader, "true")
		ctx := svc.WithOpenAIAgentMessageRecovery(t.Context(), c, []byte(source), "fixture", "gpt-5")
		require.True(t, openAIAgentRecoveryPreservesHistory(ctx))
		_, err := svc.Forward(ctx, c, newOpenAIOAuthNamespaceTestAccount(), []byte(source))
		require.NoError(t, err)
		require.Len(t, up.requests, 1)
		checkWire(t, up.lastBody)
		require.Equal(t, "python", gjson.Get(rec.Body.String(), "output.0.name").Str, rec.Body.String())
	})
	for _, mode := range []string{OpenAIWSIngressModePassthrough, OpenAIWSIngressModeCtxPool} {
		t.Run(mode, func(t *testing.T) {
			svc, account, up := deepseekLiteWSFixture(t, mode, AccountTypeOAuth)
			svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
			c, _ := newTurnStateTestContext(t, 7, "fixture")
			ctx := svc.WithOpenAIWSAgentRecovery(t.Context(), c, []byte(source), "fixture", "gpt-5")
			require.True(t, openAIAgentRecoveryPreservesHistory(ctx))
			server, done := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
				c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
				return nil
			})
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, source)
			defer func() { _ = client.CloseNow() }()
			select {
			case wire := <-up.writes:
				checkWire(t, wire)
			case err := <-done:
				t.Fatalf("protected frame refused before upstream write: %v", err)
			case <-time.After(3 * time.Second):
				t.Fatal("missing protected upstream frame")
			}
			up.Send(terminal)
			event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.Equal(t, "python", gjson.GetBytes(event, "response.output.0.name").Str)
			// An explicit literal alias belongs to the next turn's own catalog.
			next := strings.ReplaceAll(source, `"name":"python"`, `"name":"python__sub2api"`)
			require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(next)))
			checkWire(t, requirePassthroughUpstreamWrite(t, up, 3*time.Second))
			up.Send(strings.Replace(terminal, "resp_ok", "resp_next", 1))
			event, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.Equal(t, codexPythonToolAlias, gjson.GetBytes(event, "response.output.0.name").Str)
		})
	}
}

func TestDeepseekSubsequentLiteFrame(t *testing.T) {
	for _, tc := range []struct {
		name, typ string
		protected bool
	}{{"oauth", AccountTypeOAuth, false}, {"apikey", AccountTypeAPIKey, false}, {"protected apikey", AccountTypeAPIKey, true}} {
		for _, mode := range []string{OpenAIWSIngressModePassthrough, OpenAIWSIngressModeCtxPool} {
			t.Run(tc.name+"/"+mode, func(t *testing.T) {
				svc, account, up := deepseekLiteWSFixture(t, mode, tc.typ)
				ctx := t.Context()
				if tc.protected {
					svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
					c, _ := newTurnStateTestContext(t, 7, "fixture")
					ctx = svc.WithOpenAIWSAgentRecovery(ctx, c, nil, "fixture", "gpt-5.1")
				}
				server, done := startPassthroughLifecycleServerWithHooks(t, ctx, svc, account, func(c *gin.Context) *OpenAIWSIngressHooks {
					c.Set("api_key", &APIKey{ID: 7, AllowLongContext: true})
					return nil
				})
				defer server.Close()
				client := dialPassthroughLifecycleClient(t, server)
				defer func() { _ = client.CloseNow() }()
				requirePassthroughUpstreamWrite(t, up, 3*time.Second)
				up.Send(deepseekRecoveryTerminal)
				_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
				fields := `"input":[{"role":"user","content":"compact"},{"type":"compaction_trigger"}],"tools":[{"type":"deepseek_web_search"},` + deepseekRecoveryNamespace + `]`
				if tc.typ == AccountTypeAPIKey {
					fields = `"parallel_tool_calls":"false"`
					if tc.protected {
						fields += `,"input":[{"type":"agent_message","encrypted_content":"fixture-agent"}]`
					}
				}
				require.NoError(t, client.Write(t.Context(), coderws.MessageText, []byte(`{"type":"response.create","model":"gpt-5.1",`+responsesLiteFrameMarker+`,`+fields+`}`)))
				if tc.typ == AccountTypeAPIKey {
					if mode == OpenAIWSIngressModePassthrough {
						_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
						var closed coderws.CloseError
						require.ErrorAs(t, err, &closed)
						require.Equal(t, coderws.StatusPolicyViolation, closed.Code)
						require.Contains(t, closed.Reason, "parallel_tool_calls")
					}
					select {
					case err := <-done:
						var closed *OpenAIWSClientCloseError
						require.ErrorAs(t, err, &closed)
						require.Equal(t, coderws.StatusPolicyViolation, closed.StatusCode())
						require.Equal(t, "responses Lite requires parallel_tool_calls to be a boolean", closed.Reason())
						require.Empty(t, up.writes)
					case <-time.After(4 * time.Second):
						t.Fatal("expected parameter-specific close")
					}
					return
				}
				wire := requirePassthroughUpstreamWrite(t, up, 3*time.Second)
				require.JSONEq(t, deepseekRecoveryNamespace, gjson.GetBytes(wire, "input.1.tools.0").Raw)
				require.True(t, compactionTriggerIsLastInputItem(wire))
				require.NotContains(t, string(wire), "deepseek_web_search")
				up.Send(deepseekRecoveryTerminal)
				_, err = readPassthroughLifecycleFrame(t, client, 3*time.Second)
				require.NoError(t, err)
			})
		}
	}
}
