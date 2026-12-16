package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func newRefusalBlockService(enabled bool) (*GatewayService, *comboCacheAndStore) {
	vals := map[string]string{}
	if enabled {
		vals[SettingKeyCyberSessionBlockEnabled] = "true"
		vals[SettingKeyCyberSessionBlockTTLSeconds] = "3600"
	}
	cache := &comboCacheAndStore{}
	svc := &GatewayService{
		cache:          cache,
		settingService: &SettingService{settingRepo: &fakeSettingRepo{vals: vals}},
	}
	return svc, cache
}

func newRefusalTestCtx(apiKeyID int64, headers map[string]string, body string) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	c.Request = req
	if apiKeyID > 0 {
		c.Set("api_key", &APIKey{ID: apiKeyID})
	}
	return c, rec
}

const refusalBody = `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}],"metadata":{"user_id":"user_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_account__session_11111111-1111-4111-8111-111111111111"}}`

func refusal403Resp() *http.Response {
	return &http.Response{
		StatusCode: http.StatusForbidden,
		Header:     http.Header{},
		Body: io.NopCloser(strings.NewReader(
			`{"type":"error","error":{"type":"permission_error","message":"This session is blocked after a refusal or fallback; start a new session to continue"}}`)),
	}
}

func TestAnthropicRefusalFirstHitMarksAndBlocksSubsequent(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	account := &Account{ID: 35, Platform: PlatformAnthropic}
	c, rec := newRefusalTestCtx(483, nil, refusalBody)

	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, account, refusal403Resp(), []byte(refusalBody)))
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Contains(t, rec.Body.String(), "session_blocked_after_refusal")
	require.Contains(t, rec.Body.String(), "start a new session")

	// 后续同会话请求（即使追加了消息）本地命中屏蔽，不再打上游。
	nextBody := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"},{"role":"assistant","content":"x"},{"role":"user","content":"again"}],"metadata":{"user_id":"user_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa_account__session_11111111-1111-4111-8111-111111111111"}}`
	c2, _ := newRefusalTestCtx(483, nil, nextBody)
	require.NotEmpty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c2, []byte(nextBody)))
}

func TestAnthropicRefusalOtherSessionAndKeyUnaffected(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	account := &Account{ID: 35, Platform: PlatformAnthropic}
	c, _ := newRefusalTestCtx(483, nil, refusalBody)
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, account, refusal403Resp(), []byte(refusalBody)))

	otherSession := strings.Replace(refusalBody, "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", 1)
	c2, _ := newRefusalTestCtx(483, nil, otherSession)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c2, []byte(otherSession)))

	c3, _ := newRefusalTestCtx(999, nil, refusalBody)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 999, c3, []byte(refusalBody)))
}

func TestAnthropicRefusalDisabledSwitchDoesNotBlock(t *testing.T) {
	svc, cache := newRefusalBlockService(false)
	account := &Account{ID: 35, Platform: PlatformAnthropic}
	c, rec := newRefusalTestCtx(483, nil, refusalBody)

	require.False(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, account, refusal403Resp(), []byte(refusalBody)))
	require.Equal(t, http.StatusOK, rec.Code)
	require.Empty(t, cache.store.blocked)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c, []byte(refusalBody)))
}

func TestAnthropicRefusalClaudeCodeHeaderIdentity(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	account := &Account{ID: 35, Platform: PlatformAnthropic}
	body := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`
	c, _ := newRefusalTestCtx(483, map[string]string{"X-Claude-Code-Session-Id": "cc-sess-1"}, body)
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, account, refusal403Resp(), []byte(body)))

	// 同 header、不同内容仍命中；不同 header 不命中。
	c2, _ := newRefusalTestCtx(483, map[string]string{"X-Claude-Code-Session-Id": "cc-sess-1"}, `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"different"}]}`)
	require.NotEmpty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c2, []byte(`{"model":"claude-opus-5-5","messages":[{"role":"user","content":"different"}]}`)))
	c3, _ := newRefusalTestCtx(483, map[string]string{"X-Claude-Code-Session-Id": "cc-sess-2"}, body)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c3, []byte(body)))
}

func TestAnthropicRefusalFingerprintFallbackExactRetryOnly(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	account := &Account{ID: 35, Platform: PlatformAnthropic}
	body := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`
	c, _ := newRefusalTestCtx(483, nil, body)
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, account, refusal403Resp(), []byte(body)))

	c2, _ := newRefusalTestCtx(483, nil, body)
	require.NotEmpty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c2, []byte(body)))
	other := `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"new"}]}`
	c3, _ := newRefusalTestCtx(483, nil, other)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(context.Background(), 483, c3, []byte(other)))
}

func TestAnthropicRefusalFingerprintSeparatesModelsAndUsers(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	const body = `{"model":"claude-sonnet-4-5","metadata":{"user_id":"alice"},"messages":[{"role":"user","content":"hi"}]}`
	ctx := context.Background()
	request, _ := newRefusalTestCtx(483, nil, body)
	svc.MarkAnthropicRefusalSessionBlocked(ctx, 483, request, []byte(body))
	require.NotEmpty(t, svc.FindAnthropicRefusalSessionBlocked(ctx, 483, request, []byte(body)))
	for _, other := range []string{
		strings.Replace(body, "claude-sonnet-4-5", "claude-opus-4-5", 1),
		strings.Replace(body, "alice", "bob", 1),
	} {
		retry, _ := newRefusalTestCtx(483, nil, other)
		require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(ctx, 483, retry, []byte(other)))
	}
}

func TestAnthropicRefusalUsesInboundIdentityAfterOAuthRewrite(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	ctx := context.Background()
	const inbound = `{"model":"claude-opus-5-5","messages":[{"role":"user","content":"hi"}]}`
	request, _ := newRefusalTestCtx(483, nil, inbound)
	svc.BindAnthropicRefusalSession(ctx, request, []byte(inbound))
	svc.BindAnthropicRefusalSession(ctx, request, []byte(refusalBody))
	account := &Account{Platform: PlatformAnthropic, Type: AccountTypeOAuth}
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(ctx, request, account, refusal403Resp(), []byte(refusalBody)))
	retry, _ := newRefusalTestCtx(483, nil, inbound)
	require.NotEmpty(t, svc.FindAnthropicRefusalSessionBlocked(ctx, 483, retry, []byte(inbound)))
	injected, _ := newRefusalTestCtx(483, nil, refusalBody)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(ctx, 483, injected, []byte(refusalBody)))
}

type refusalContextCache struct {
	*comboCacheAndStore
	writeErr error
	deadline time.Time
}

func (cache *refusalContextCache) SetCyberSessionBlocked(ctx context.Context, scope string, keys []string, ttl time.Duration) error {
	cache.writeErr = ctx.Err()
	cache.deadline, _ = ctx.Deadline()
	return cache.comboCacheAndStore.SetCyberSessionBlocked(ctx, scope, keys, ttl)
}

func TestAnthropicRefusalWriteSurvivesClientCancellation(t *testing.T) {
	svc, store := newRefusalBlockService(true)
	cache := &refusalContextCache{comboCacheAndStore: store}
	svc.cache = cache
	request, _ := newRefusalTestCtx(483, nil, refusalBody)
	ctx, cancel := context.WithCancel(request.Request.Context())
	cancel()
	start := time.Now()
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(ctx, request, &Account{Platform: PlatformAnthropic}, refusal403Resp(), []byte(refusalBody)))
	require.NotEmpty(t, store.store.blocked)
	require.NoError(t, cache.writeErr)
	require.False(t, cache.deadline.Before(start.Add(500*time.Millisecond)))
	require.False(t, cache.deadline.After(time.Now().Add(500*time.Millisecond)))
}

func TestAnthropicRefusalCyberAllowlistSkipsReadsAndWrites(t *testing.T) {
	svc, cache := newRefusalBlockService(true)
	repo, ok := svc.settingService.settingRepo.(*fakeSettingRepo)
	require.True(t, ok)
	repo.vals[SettingKeyCyberPolicyUserAllowlist] = "42"
	ctx := context.Background()
	request, rec := newRefusalTestCtx(483, nil, refusalBody)
	request.Keys["api_key"] = &APIKey{ID: 483, UserID: 42}
	require.True(t, svc.interceptAnthropicRefusalSessionBlocked(ctx, request, &Account{Platform: PlatformAnthropic}, refusal403Resp(), []byte(refusalBody)))
	require.Equal(t, http.StatusForbidden, rec.Code)
	require.Empty(t, cache.store.blocked)
	other, _ := newRefusalTestCtx(483, nil, refusalBody)
	svc.MarkAnthropicRefusalSessionBlocked(ctx, 483, other, []byte(refusalBody))
	require.NotEmpty(t, cache.store.blocked)
	require.Empty(t, svc.FindAnthropicRefusalSessionBlocked(ctx, 483, request, []byte(refusalBody)))
	require.Zero(t, cache.store.findCalls)
}

func TestIsAnthropicRefusalSessionBlocked(t *testing.T) {
	require.True(t, IsAnthropicRefusalSessionBlocked(403, []byte("This SESSION IS BLOCKED AFTER A REFUSAL or fallback")))
	require.False(t, IsAnthropicRefusalSessionBlocked(401, []byte("This session is blocked after a refusal")))
	require.False(t, IsAnthropicRefusalSessionBlocked(403, []byte(`{"error":{"message":"forbidden"}}`)))
	require.False(t, IsAnthropicRefusalSessionBlocked(403, nil))
}

func TestAnthropicRefusalNonAnthropicAccountNotIntercepted(t *testing.T) {
	svc, _ := newRefusalBlockService(true)
	c, _ := newRefusalTestCtx(483, nil, refusalBody)
	require.False(t, svc.interceptAnthropicRefusalSessionBlocked(context.Background(), c, &Account{ID: 1, Platform: PlatformOpenAI}, refusal403Resp(), []byte(refusalBody)))
}
