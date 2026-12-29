package service

import (
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/coder/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

func TestOpenAIPreserveReasoningIDHTTP(t *testing.T) {
	const body = `{"model":"gpt-5.1","stream":true,"store":false,"input":[
		{"type":"reasoning","id":"rs_first","encrypted_content":"opaque","status":"completed","call_id":"invalid"},
		{"type":"reasoning","id":"rs_empty","encrypted_content":" "},
		{"type":"item_reference","id":"rs_first"},
		{"type":"reasoning","encrypted_content":"no-id"},
		{"type":"reasoning","id":"item_bad","encrypted_content":"bad-id"},
		{"type":"message","role":"user","content":"continue"}]}`
	for _, tc := range []struct {
		name                 string
		passthrough, enabled bool
	}{
		{"sse_off", false, false},
		{"sse_on", false, true},
		{"passthrough_off", true, false},
		{"passthrough_on", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			upstream := &httpUpstreamRecorder{resp: newStreamLineageSSEResponse(streamLineageDoneEvent)}
			svc := newStreamLineageHTTPService(upstream)
			svc.settingService = NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{
				SettingKeyOpenAIPreserveReasoningID: strconv.FormatBool(tc.enabled),
			}}, svc.cfg)
			account := newStreamLineageHTTPAccount()
			account.Extra = map[string]any{"openai_passthrough": tc.passthrough}
			c, _ := newStreamLineageTestContext(tc.name)
			_, err := svc.Forward(t.Context(), c, account, []byte(body))
			require.NoError(t, err)
			items := gjson.GetBytes(upstream.lastBody, "input").Array()
			require.Len(t, items, 4)
			require.Equal(t, tc.enabled, items[0].Get("id").Exists())
			if tc.enabled {
				require.Equal(t, "rs_first", items[0].Get("id").String())
			}
			require.Equal(t, "opaque", items[0].Get("encrypted_content").String())
			require.True(t, items[0].Get("summary").IsArray())
			require.False(t, items[0].Get("call_id").Exists())
			require.False(t, items[0].Get("status").Exists())
			require.False(t, items[1].Get("id").Exists())
			require.False(t, items[2].Get("id").Exists())
			require.Equal(t, "continue", items[3].Get("content").String())
		})
	}
}

func TestOpenAIPreserveReasoningIDRetry(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	upstream := &httpUpstreamSequenceRecorder{responses: []*http.Response{
		{StatusCode: http.StatusBadRequest, Header: http.Header{"Content-Type": {"application/json"}},
			Body: io.NopCloser(strings.NewReader(`{"error":{"code":"invalid_encrypted_content","type":"invalid_request_error","message":"The encrypted content could not be verified."}}`))},
		newStreamLineageSSEResponse(streamLineageDoneEvent),
	}}
	svc := newStreamLineageHTTPService(upstream)
	svc.settingService = NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIPreserveReasoningID: "true"}}, svc.cfg)
	c, _ := newStreamLineageTestContext("retry")
	body := []byte(`{"store":false,"model":"gpt-5.1","stream":true,"input":[{"type":"reasoning","id":"rs_stale","encrypted_content":"stale","summary":[]},{"type":"input_text","text":"continue"}]}`)
	_, err := svc.Forward(t.Context(), c, newStreamLineageHTTPAccount(), body)
	require.NoError(t, err)
	require.Len(t, upstream.bodies, 2)
	require.Equal(t, "rs_stale", gjson.GetBytes(upstream.bodies[0], "input.0.id").String())
	require.JSONEq(t, `{"type":"reasoning","summary":[]}`, gjson.GetBytes(upstream.bodies[1], "input.0").Raw)

	// The bridge and pool also keep an independent copy of prior replay items.
	fresh := json.RawMessage(`{"type":"reasoning","id":"rs_ok","encrypted_content":"fresh"}`)
	items := []json.RawMessage{json.RawMessage(gjson.GetBytes(body, "input.0").Raw), fresh}
	clean, count := stripOpenAIInvalidEncryptedContentFromReplayItems(items, openAIEncryptedDigestSet([]string{openAIEncryptedContentDigest("stale")}), true)
	require.Equal(t, 1, count)
	require.JSONEq(t, `{"type":"reasoning","summary":[]}`, string(clean[0]))
	require.Equal(t, fresh, clean[1])
}

func TestOpenAIPreserveReasoningIDWebSocket(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	upstream := newStagedPassthroughConn()
	svc := newPassthroughLifecycleService(passthroughLifecycleConfig(), upstream)
	svc.settingService = NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIPreserveReasoningID: "true"}}, svc.cfg)
	server, _ := startPassthroughLifecycleServer(t, t.Context(), svc, passthroughLifecycleAccount())
	defer server.Close()
	const frame = `{"type":"response.create","model":"gpt-5.1","store":false,"input":[{"type":"reasoning","id":"rs_previous","encrypted_content":"opaque","summary":[]},{"type":"input_text","text":"next"}]}`
	client := dialPassthroughLifecycleClientWithPayload(t, server, frame)
	defer func() { _ = client.CloseNow() }()
	for i := 0; i < 2; i++ {
		if i > 0 {
			require.NoError(t, client.Write(t.Context(), websocket.MessageText, []byte(frame)))
		}
		wire := requirePassthroughUpstreamWrite(t, upstream, 3*time.Second)
		require.Equal(t, "rs_previous", gjson.GetBytes(wire, "input.0.id").String())
		upstream.Send(`{"type":"response.completed","response":{"id":"resp_` + strconv.Itoa(i) + `","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)
		_, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
		require.NoError(t, err)
	}
}

func TestOpenAIPreserveReasoningIDAgentReplay(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	svc := &OpenAIGatewayService{cfg: &config.Config{}}
	svc.cfg.Gateway.DisableEncryptedAgentOwnerBinding = true
	svc.settingService = NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIPreserveReasoningID: "true"}}, svc.cfg)
	source := []byte(issue842Source)
	prepared, err := svc.PrepareOpenAIAgentReplayBody(t.Context(), source)
	require.NoError(t, err)
	require.Equal(t, "rs_fixture842", gjson.GetBytes(prepared, "input.1.id").String())
	oauth, err := svc.projectOpenAIAgentAccountReplay(t.Context(), &Account{Platform: PlatformOpenAI, Type: AccountTypeOAuth}, prepared, "http")
	require.NoError(t, err)
	require.False(t, gjson.GetBytes(oauth, "input.1.id").Exists())

	manager, _, account := issue715WSManager(t, svc, t.Context())
	defer manager.abort()
	payload, err := manager.prepareReadable(account, source)
	require.NoError(t, err)
	require.Equal(t, "rs_fixture842", gjson.GetBytes(payload, "input.1.id").String())
	modified, err := sjson.SetBytes(payload, "input.1.id", "rs_different")
	require.NoError(t, err)
	err = manager.beginSocket(account, source, modified, "wss://native.example/v1/responses", http.Header{"Authorization": {"Bearer fixture"}}, "ctx_pool")
	var refusal *OpenAIAgentRecoveryError
	require.ErrorAs(t, err, &refusal)
	require.Equal(t, "wire_changed", refusal.Reason)
}

func TestOpenAIPreserveReasoningIDTypedRecovery(t *testing.T) {
	input := []map[string]any{
		{"type": "reasoning", "id": "rs_stale", "encrypted_content": "stale", "summary": []any{}},
		{"type": "reasoning", "id": "rs_fresh", "encrypted_content": "fresh"},
		{"type": "reasoning", "id": "rs_first", "encrypted_content": "shared"},
		{"type": "reasoning", "id": "rs_second", "encrypted_content": "shared"},
	}
	body := map[string]any{"input": input}
	invalid := openAIEncryptedDigestSet([]string{openAIEncryptedContentDigest("stale"), openAIEncryptedContentDigest("shared")})
	require.Equal(t, 1, stripOpenAIInvalidEncryptedContentItems(body, invalid, true))
	require.Equal(t, map[string]any{"type": "reasoning", "summary": []any{}}, input[0])
	require.Equal(t, "rs_fresh", input[1]["id"])
	require.Equal(t, "rs_first", input[2]["id"])
	require.Equal(t, "rs_second", input[3]["id"])
}

func TestOpenAIPreserveReasoningIDWSIngress(t *testing.T) {
	const frame = `{"type":"response.create","model":"gpt-5.1","store":false,"input":[{"type":"reasoning","id":"rs_previous","encrypted_content":"opaque","summary":[]},{"type":"input_text","text":"next"}]}`
	for _, mode := range []string{"ctx_pool", "http_bridge"} {
		t.Run(mode, func(t *testing.T) {
			resetGatewayForwardingSettingsCacheForTest(t)
			cfg := newWSFailLoudTestConfig()
			upstream := &httpUpstreamRecorder{resp: newStreamLineageSSEResponse(streamLineageDoneEvent)}
			ws := &openAIWSCaptureConn{events: [][]byte{[]byte(`{"type":"response.completed","response":{"id":"resp_done","model":"gpt-5.1","usage":{"input_tokens":1,"output_tokens":1}}}`)}}
			pool := newOpenAIWSConnPool(cfg)
			defer pool.Close()
			pool.setClientDialerForTest(&openAIWSCaptureDialer{conn: ws})
			svc := &OpenAIGatewayService{
				cfg: cfg, httpUpstream: upstream, openaiWSPool: pool,
				cache: &stubGatewayCache{}, openaiWSResolver: NewOpenAIWSProtocolResolver(cfg),
				toolCorrector:  NewCodexToolCorrector(),
				settingService: NewSettingService(&gatewayTTLSettingRepo{data: map[string]string{SettingKeyOpenAIPreserveReasoningID: "true"}}, cfg),
			}
			account := newStreamLineageHTTPAccount()
			account.Extra = map[string]any{"responses_websockets_v2_enabled": true}
			server, done := startPassthroughLifecycleServer(t, t.Context(), svc, account, &OpenAIWSIngressHooks{ForceHTTPBridge: mode == "http_bridge"})
			defer server.Close()
			client := dialPassthroughLifecycleClientWithPayload(t, server, frame)
			defer func() { _ = client.CloseNow() }()
			event, err := readPassthroughLifecycleFrame(t, client, 3*time.Second)
			require.NoError(t, err)
			require.Equal(t, "response.completed", gjson.GetBytes(event, "type").String())
			require.NoError(t, client.Close(websocket.StatusNormalClosure, "done"))
			select {
			case err := <-done:
				require.NoError(t, err)
			case <-time.After(5 * time.Second):
				t.Fatal("ingress did not close")
			}
			wire := upstream.lastBody
			if mode == "ctx_pool" {
				ws.mu.Lock()
				defer ws.mu.Unlock()
				wire, err = json.Marshal(ws.lastWrite)
				require.NoError(t, err)
			}
			require.Equal(t, "rs_previous", gjson.GetBytes(wire, "input.0.id").String())
			require.Equal(t, "opaque", gjson.GetBytes(wire, "input.0.encrypted_content").String())
		})
	}
}

func TestOpenAIPreserveReasoningIDRejectionAttribution(t *testing.T) {
	const diagnostic = "The encrypted content for item 'rs_a' could not be verified."
	body := []byte(`{"input":[{"type":"reasoning","id":"rs_a","encrypted_content":"one"},{"type":"reasoning","id":"rs_b","encrypted_content":"two"}]}`)
	digests, targeted := collectOpenAIEncryptedContentDigestsForErrorRaw(body, diagnostic)
	require.True(t, targeted)
	require.Equal(t, []string{openAIEncryptedContentDigest("one")}, digests)

	duplicate, err := sjson.SetBytes(body, "input.1.id", "rs_a")
	require.NoError(t, err)
	digests, targeted = collectOpenAIEncryptedContentDigestsForErrorRaw(duplicate, diagnostic)
	require.False(t, targeted)
	require.Empty(t, digests)
}
