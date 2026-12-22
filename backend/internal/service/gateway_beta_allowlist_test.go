package service

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func betaAllowlistGateway(raw string) *GatewayService {
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}
	repo := &betaPolicySettingRepoStub{values: map[string]string{SettingKeyBetaPolicySettings: raw}}
	return &GatewayService{
		cfg: cfg, settingService: NewSettingService(repo, nil),
		responseHeaderFilter: compileResponseHeaderFilter(cfg),
		rateLimitService:     &RateLimitService{}, deferredService: &DeferredService{},
	}
}

func TestBetaAllowlistPassthrough(t *testing.T) {
	const rule = `{"rules":[{"beta_token":"preview-a","action":"filter","scope":"apikey","allow_account_ids":[201],"allow_group_ids":[42]},
      {"beta_token":"preview-b","action":"filter","scope":"all"}]}`
	const payload = `{"model":"claude-test","messages":[{"role":"user","content":"test"}],"stream":true,"max_tokens":8}`
	for _, tc := range []struct {
		name    string
		id      int64
		group   int64
		header  string
		allowed bool
	}{
		{"listed account", 201, 41, "preview-a, untouched", true},
		{"unlisted account", 202, 41, "preview-a", false},
		{"listed group", 202, 42, "preview-a", true},
		{"unlisted token", 201, 42, "preview-a, preview-b", false},
		{"do not inject", 201, 41, "untouched", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := betaAllowlistGateway(rule)
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", strings.NewReader(payload))
			c.Request.Header.Set("Anthropic-Beta", tc.header)
			account := newAnthropicAPIKeyAccountForTest()
			account.ID = tc.id
			upstream := &anthropicHTTPUpstreamRecorder{resp: &http.Response{
				StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}},
				Body: io.NopCloser(strings.NewReader("data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":3}}}\n\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":1}}\n\ndata: {\"type\":\"message_stop\"}\n\n")),
			}}
			g.httpUpstream = upstream
			parsed := &ParsedRequest{Body: NewRequestBodyRef([]byte(payload)), Model: "claude-test", Stream: true}
			account.GroupIDs = []int64{41, 42}
			_, err := g.Forward(WithBetaPolicyGroup(t.Context(), &tc.group), c, account, parsed)
			if !tc.allowed {
				var blocked *BetaBlockedError
				require.ErrorAs(t, err, &blocked)
				require.Nil(t, upstream.lastReq)
				return
			}
			require.NoError(t, err)
			require.NotNil(t, upstream.lastReq)
			require.Equal(t, tc.header, getHeaderRaw(upstream.lastReq.Header, "anthropic-beta"))
			require.Equal(t, []byte(payload), upstream.lastBody)
			require.Contains(t, recorder.Body.String(), "message_stop")
		})
	}
}

func TestBetaAllowlistEffectiveRuleAndAttempt(t *testing.T) {
	const settings = `{"rules":[
        {"beta_token":"legacy","action":"filter","scope":"all"},
        {"beta_token":"by-model","action":"pass","scope":"all","model_whitelist":["model-*"],
            "fallback_action":"filter","allow_group_ids":[42]},
        {"beta_token":"by-account","action":"filter","scope":"apikey","allow_account_ids":[201]},
        {"beta_token":"other-scope","action":"filter","scope":"bedrock","allow_group_ids":[42]},
        {"beta_token":"denied","action":"filter","scope":"all","allow_account_ids":[201]},
        {"beta_token":"denied","action":"block","scope":"all","allow_group_ids":[42],"error_message":"denied"},
        {"beta_token":"fallback-block","action":"pass","scope":"all","model_whitelist":["safe"],
          "fallback_action":"block","allow_account_ids":[201],"allow_group_ids":[42]}
    ]}`
	g := betaAllowlistGateway(settings)
	a := newAnthropicAPIKeyAccountForTest()
	a.GroupIDs = []int64{41, 42}
	group, other := int64(42), int64(41)
	ctx := WithBetaPolicyGroup(t.Context(), &group)
	p := g.evaluateBetaPolicy(ctx, "by-model, by-account", a, "unmatched")
	require.Nil(t, p.blockErr)
	require.Equal(t, map[string]struct{}{"legacy": {}}, p.filterSet)
	require.NotNil(t, g.evaluateBetaPolicy(ctx, "denied", a, "safe").blockErr)
	require.NotNil(t, g.evaluateBetaPolicy(ctx, "fallback-block", a, "other").blockErr)
	// A new attempt may change either the account or the group.
	a.ID = 202
	p = g.evaluateBetaPolicy(ctx, "", a, "unmatched")
	require.Contains(t, p.filterSet, "by-account")
	require.NotContains(t, p.filterSet, "by-model")
	ctx = WithBetaPolicyGroup(ctx, &other)
	require.Contains(t, g.evaluateBetaPolicy(ctx, "", a, "unmatched").filterSet, "by-model")
	require.NotContains(t, g.evaluateBetaPolicy(ctx, "", a, "model-one").filterSet, "by-model")
	require.Contains(t, g.evaluateBetaPolicy(WithBetaPolicyGroup(ctx, nil), "", a, "unmatched").filterSet, "by-model")
	require.Contains(t, g.evaluateBetaPolicy(t.Context(), "", a, "unmatched").filterSet, "by-model")
}

func TestBetaAllowlistDefaults(t *testing.T) {
	g := betaAllowlistGateway("")
	p := g.evaluateBetaPolicy(t.Context(), "", newAnthropicAPIKeyAccountForTest(), "claude-opus-5")
	require.Contains(t, p.filterSet, "context-1m-2025-08-07")
	require.Contains(t, p.filterSet, "fast-mode-2026-02-01")
}
