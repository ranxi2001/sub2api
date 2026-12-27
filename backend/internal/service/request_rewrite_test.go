package service

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/klauspost/compress/zstd"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func testRewrites(t *testing.T, rules string) *compiledRewrites {
	t.Helper()
	var list []RequestRewriteRule
	require.NoError(t, json.Unmarshal([]byte(rules), &list))
	compiled, err := compileRequestRewrites(list)
	require.NoError(t, err)
	return compiled
}

func rewrittenRequest(t *testing.T, rules, address, body string, header http.Header) (*http.Request, string) {
	t.Helper()
	ctx := withRequestRewrite(context.Background(), testRewrites(t, rules), header, []byte(body))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, address, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	out := ApplyRequestRewrites(req, 7)
	sent, err := io.ReadAll(out.Body)
	require.NoError(t, err)
	require.Equal(t, int64(len(sent)), out.ContentLength)
	return out, string(sent)
}

const priorityRewrite = `[{"name":"Fast lane","when":[{"field":"header","key":"x-priority","op":"is","values":["fast"]}],
	"changes":[{"target":"param","action":"set","key":"service_tier","value":"priority"}]}]`

func TestRequestRewriteFollowsTheCustomersHeader(t *testing.T) {
	out, sent := rewrittenRequest(t, priorityRewrite, "https://api.openai.com/v1/responses", `{"model":"gpt-5","input":"hi"}`, http.Header{"X-Priority": {"fast"}})
	require.JSONEq(t, `{"model":"gpt-5","input":"hi","service_tier":"priority"}`, sent)
	require.Equal(t, "priority", *sentServiceTier(out.Context(), nil), "the charge uses the tier that was sent")

	_, sent = rewrittenRequest(t, priorityRewrite, "https://api.openai.com/v1/responses", `{"model":"gpt-5"}`, http.Header{"X-Priority": {"slow"}})
	require.JSONEq(t, `{"model":"gpt-5"}`, sent)
	_, sent = rewrittenRequest(t, priorityRewrite, "https://api.openai.com/v1/models", `{"model":"gpt-5"}`, http.Header{"X-Priority": {"fast"}})
	require.JSONEq(t, `{"model":"gpt-5"}`, sent, "only calls that generate something change")
}

func TestRequestRewriteOnRoutesWithTheirOwnPath(t *testing.T) {
	ctx := withRequestRewrite(context.Background(), testRewrites(t, priorityRewrite), http.Header{"X-Priority": {"fast"}}, []byte(`{"model":"gpt-5"}`))
	account := &Account{ID: 7, Credentials: map[string]any{"api_key": "k"}, upstreamRoute: &UpstreamRoute{To: APIFormatSame, URL: "https://vendor.example/generate"}}
	for path, want := range map[string]string{
		"/v1/responses":          `{"model":"gpt-5","service_tier":"priority"}`,
		"/v1/images/generations": `{"model":"gpt-5","service_tier":"priority"}`,
		"/v1/models/gpt-5":       `{"model":"gpt-5"}`,
	} {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.com"+path, strings.NewReader(`{"model":"gpt-5"}`))
		require.NoError(t, err)
		_, err = sendUpstreamRoute(account, req, nil, func(raw string) (string, error) { return raw, nil }, func(req *http.Request) (*http.Response, error) {
			require.Equal(t, "/generate", req.URL.Path)
			sent, err := io.ReadAll(ApplyRequestRewrites(req, 7).Body)
			require.NoError(t, err)
			require.JSONEq(t, want, string(sent), path)
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})
		require.NoError(t, err)
	}
}

func TestRequestRewriteChanges(t *testing.T) {
	rules := `[{"name":"All","changes":[
		{"target":"param","action":"default","key":"temperature","value":0.5},
		{"target":"param","action":"default","key":"top_p","value":0.9},
		{"target":"param","action":"rename","key":"max_tokens","to":"max_completion_tokens"},
		{"target":"param","action":"remove","key":"metadata.secret"},
		{"target":"param","action":"set","key":"user","value":"team-{{header.x-team}}"},
		{"target":"param","action":"set","key":"copied","value":"{{param.max_tokens}}"},
		{"target":"param","action":"set","key":"absent","value":"{{header.x-absent}}"},
		{"target":"header","action":"append","key":"X-Features","value":"b"},
		{"target":"header","action":"set","key":"X-Team","value":"{{header.x-team}}"},
		{"target":"header","action":"remove","key":"X-Drop"}]}]`
	body := `{"model":"m","temperature":1,"max_tokens":64,"metadata":{"secret":"s","kept":1}}`
	ctx := withRequestRewrite(context.Background(), testRewrites(t, rules), http.Header{"X-Team": {"red"}}, []byte(body))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://up.example.com/v1/chat/completions", strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("X-Features", "a")
	req.Header["x-drop"] = []string{"1"}
	out := ApplyRequestRewrites(req, 7)
	sent, _ := io.ReadAll(out.Body)
	require.JSONEq(t, `{"model":"m","temperature":1,"top_p":0.9,"max_completion_tokens":64,"metadata":{"kept":1},"user":"team-red","copied":64}`, string(sent))
	require.Equal(t, "a,b", out.Header.Get("X-Features"))
	require.Equal(t, "red", getHeaderRaw(out.Header, "x-team"))
	require.NotContains(t, out.Header, "x-drop")

	require.Equal(t, "a", req.Header.Get("X-Features"), "another attempt starts from the original")
	original, _ := req.GetBody()
	raw, _ := io.ReadAll(original)
	require.Equal(t, body, string(raw))
	require.Same(t, out, ApplyRequestRewrites(out, 7), "a call through a second transport is not changed twice")
	again, _ := out.GetBody()
	raw, _ = io.ReadAll(again)
	require.Equal(t, sent, raw)
}

func TestRequestRewriteScope(t *testing.T) {
	group := int64(3)
	for scope, want := range map[string]bool{
		`"models":["gpt-*"]`:             true,
		`"models":["upstream-name"]`:     true,
		`"models":["claude-*"]`:          false,
		`"hosts":["*.example.com"]`:      true,
		`"hosts":["https://a.b/v1"]`:     false,
		`"hosts":["up.example.com:443"]`: false,
		`"accounts":[7]`:                 true,
		`"accounts":[8]`:                 false,
		`"groups":[3]`:                   true,
		`"groups":[4]`:                   false,
		`"disabled":true`:                false,
	} {
		rules := `[{"name":"One",` + scope + `,"changes":[{"target":"param","action":"set","key":"seen","value":true}]}]`
		ctx := WithHeaderOverrideRequestScope(context.Background(), 1, 2, &group)
		ctx = withRequestRewrite(ctx, testRewrites(t, rules), http.Header{}, []byte(`{"model":"GPT-5"}`))
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://up.example.com/v1/responses", strings.NewReader(`{"model":"upstream-name"}`))
		require.NoError(t, err)
		sent, _ := io.ReadAll(ApplyRequestRewrites(req, 7).Body)
		require.Equal(t, want, gjson.GetBytes(sent, "seen").Bool(), scope)
	}
}

func TestRequestRewriteCompressedBody(t *testing.T) {
	body := `{"model":"gpt-5"}`
	encoder, err := zstd.NewWriter(nil)
	require.NoError(t, err)
	packed := encoder.EncodeAll([]byte(body), nil)
	ctx := withRequestRewrite(context.Background(), testRewrites(t, priorityRewrite), http.Header{"X-Priority": {"fast"}}, []byte(body))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://chatgpt.com/backend-api/codex/responses", bytes.NewReader(packed))
	require.NoError(t, err)
	req.Header.Set("Content-Encoding", codexRequestContentEncoding)
	sent, _ := io.ReadAll(ApplyRequestRewrites(req, 7).Body)
	decoder, err := zstd.NewReader(nil)
	require.NoError(t, err)
	plain, err := decoder.DecodeAll(sent, nil)
	require.NoError(t, err)
	require.JSONEq(t, `{"model":"gpt-5","service_tier":"priority"}`, string(plain))
}

func TestRequestRewriteWebSocketUsesCurrentRules(t *testing.T) {
	rules := testRewrites(t, priorityRewrite)
	ctx := context.WithValue(context.Background(), rewriteConnectionCtxKey{}, &rewriteConnection{
		rules: func(context.Context) *compiledRewrites { return rules }, header: http.Header{"X-Priority": {"fast"}},
	})
	account := &Account{ID: 7}
	event := `{"type":"response.create","model":"gpt-5"}`
	turn := withRewriteTurn(ctx, []byte(event))
	sent := rewriteUpstreamEvent(turn, account, "wss://api.openai.com/v1/responses", []byte(event))
	require.Equal(t, "priority", gjson.GetBytes(sent, "service_tier").String())
	require.Equal(t, "priority", *sentServiceTier(turn, nil))
	cancel := `{"type":"response.cancel"}`
	require.Equal(t, cancel, string(rewriteUpstreamEvent(turn, account, "wss://api.openai.com/v1/responses", []byte(cancel))))

	rules = testRewrites(t, `[]`)
	turn = withRewriteTurn(turn, []byte(event))
	require.Equal(t, event, string(rewriteUpstreamEvent(turn, account, "wss://api.openai.com/v1/responses", []byte(event))), "a rule that was removed ends with the next turn")
	require.Nil(t, sentServiceTier(turn, nil))
}

func TestRequestRewriteTierDecidesTheCharge(t *testing.T) {
	flex := "flex"
	remove := `[{"name":"No tier","changes":[{"target":"param","action":"remove","key":"service_tier"}]}]`
	out, sent := rewrittenRequest(t, remove, "https://api.openai.com/v1/responses", `{"model":"gpt-5","service_tier":"flex"}`, http.Header{})
	require.JSONEq(t, `{"model":"gpt-5"}`, sent)
	require.Nil(t, sentServiceTier(out.Context(), &flex))
	require.Equal(t, &flex, sentServiceTier(context.Background(), &flex))
	copied := CopyPricingRequest(out.Context(), context.Background())
	require.Nil(t, sentServiceTier(copied, &flex), "the usage record runs in a context of its own")
}

func TestRequestRewriteValidation(t *testing.T) {
	for _, change := range []string{
		`{"target":"param","action":"set","key":"model","value":"x"}`,
		`{"target":"param","action":"remove","key":"stream"}`,
		`{"target":"param","action":"rename","key":"a","to":"model"}`,
		`{"target":"param","action":"append","key":"a","value":"x"}`,
		`{"target":"param","action":"set","key":"a"}`,
		`{"target":"param","action":"set","key":"a.*","value":1}`,
		`{"target":"param","action":"set","key":"a.5000000","value":1}`,
		`{"target":"param","action":"set","key":"a","value":"{{header.x"}`,
		`{"target":"header","action":"set","key":"Authorization","value":"x"}`,
		`{"target":"header","action":"set","key":"Content-Length","value":"1"}`,
		`{"target":"header","action":"set","key":"X-A","value":"a\nb"}`,
		`{"target":"header","action":"rename","key":"X-A","to":"X-B"}`,
		`{"target":"query","action":"set","key":"a","value":"x"}`,
	} {
		var item RequestChange
		require.NoError(t, json.Unmarshal([]byte(change), &item))
		_, err := compileRequestRewrites([]RequestRewriteRule{{Name: "One", Changes: []RequestChange{item}}})
		require.Error(t, err, change)
	}
	_, err := compileRequestRewrites([]RequestRewriteRule{{Name: "Nothing to do"}})
	require.Error(t, err)
}

func TestPreviewRequestRewrites(t *testing.T) {
	var rules []RequestRewriteRule
	require.NoError(t, json.Unmarshal([]byte(priorityRewrite), &rules))
	result, err := PreviewRequestRewrites(RequestRewritePreview{Rules: rules, Headers: map[string]string{"x-priority": "fast"}, Body: json.RawMessage(`{"model":"gpt-5"}`), Host: "api.openai.com"})
	require.NoError(t, err)
	require.Equal(t, []string{"Fast lane"}, result.Matched)
	require.JSONEq(t, `{"model":"gpt-5","service_tier":"priority"}`, string(result.Body))
	result, err = PreviewRequestRewrites(RequestRewritePreview{Rules: rules, Body: json.RawMessage(`{"model":"gpt-5"}`)})
	require.NoError(t, err)
	require.Empty(t, result.Matched)
}
