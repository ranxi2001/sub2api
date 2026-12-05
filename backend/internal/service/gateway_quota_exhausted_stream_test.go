//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type quotaStreamWrite struct {
	id     int64
	model  string
	until  time.Time
	reason string
}

type quotaStreamRepo struct {
	AccountRepository
	t                 *testing.T
	account           *Account
	writes            []quotaStreamWrite
	attempts          int
	failFirst         error
	timeoutFirst      bool
	contexts          []context.Context
	beforeWrite       func()
	schedulableWrites int
}

func (r *quotaStreamRepo) persist(ctx context.Context, write quotaStreamWrite) error {
	r.t.Helper()
	if r.beforeWrite != nil {
		r.beforeWrite()
	}
	require.NoError(r.t, ctx.Err(), "persistence must survive request cancellation")
	deadline, ok := ctx.Deadline()
	require.True(r.t, ok, "detached persistence must be bounded")
	require.Positive(r.t, time.Until(deadline))
	require.LessOrEqual(r.t, time.Until(deadline), 5*time.Second)
	r.contexts = append(r.contexts, ctx)
	r.attempts++
	if r.attempts == 1 {
		if r.timeoutFirst {
			<-ctx.Done()
			require.ErrorIs(r.t, ctx.Err(), context.DeadlineExceeded)
			return ctx.Err()
		}
		if r.failFirst != nil {
			return r.failFirst
		}
	}
	r.writes = append(r.writes, write)
	return nil
}

func (r *quotaStreamRepo) SetTempUnschedulable(ctx context.Context, id int64, until time.Time, reason string) error {
	if err := r.persist(ctx, quotaStreamWrite{id: id, until: until, reason: reason}); err != nil {
		return err
	}
	// Simulate the independent persisted snapshot, not the in-flight object.
	r.account.TempUnschedulableUntil = &until
	r.account.TempUnschedulableReason = reason
	return nil
}

func (r *quotaStreamRepo) SetModelRateLimit(ctx context.Context, id int64, model string, until time.Time, reason ...string) error {
	return r.persist(ctx, quotaStreamWrite{id: id, model: model, until: until, reason: strings.Join(reason, "")})
}

func (r *quotaStreamRepo) SetSchedulable(context.Context, int64, bool) error {
	r.schedulableWrites++
	r.t.Error("SSE policy must not mutate the manual scheduling switch")
	return nil
}

func (r *quotaStreamRepo) GetByID(context.Context, int64) (*Account, error) {
	return r.account, nil
}

func (r *quotaStreamRepo) ClearTempUnschedulable(context.Context, int64) error {
	r.account.TempUnschedulableUntil = nil
	r.account.TempUnschedulableReason = ""
	return nil
}

func (r *quotaStreamRepo) ClearModelRateLimits(context.Context, int64) error { return nil }

func quotaStreamAccount(endpoint string) *Account {
	a := newAnthropicOAuthAccountForPartialUsageTest()
	if endpoint != "messages" {
		a.Type = AccountTypeAPIKey
		a.Credentials = map[string]any{"api_key": "fixture-key"}
	}
	a.Credentials["temp_unschedulable_enabled"] = true
	a.Credentials["temp_unschedulable_rules"] = []any{map[string]any{
		"error_code":       float64(403),
		"keywords":         []any{"quota", "额度", "balance", "余额"},
		"duration_minutes": float64(1),
		"scope":            TempUnschedScopeAccount,
		"stream_timing":    TempUnschedStreamAfter,
	}}
	return a
}

func quotaStreamRule(a *Account) map[string]any {
	return a.Credentials["temp_unschedulable_rules"].([]any)[0].(map[string]any)
}

func quotaStreamService(t *testing.T, a *Account) (*GatewayService, *quotaStreamRepo, *queuedHTTPUpstreamStub) {
	t.Helper()
	stored := *a
	repo := &quotaStreamRepo{t: t, account: &stored}
	upstream := &queuedHTTPUpstreamStub{}
	cfg := &config.Config{Gateway: config.GatewayConfig{MaxLineSize: defaultMaxLineSize}}
	return &GatewayService{
		cfg:                  cfg,
		responseHeaderFilter: compileResponseHeaderFilter(cfg),
		httpUpstream:         upstream,
		accountRepo:          repo,
		rateLimitService:     NewRateLimitService(repo, nil, cfg, nil, nil),
		deferredService:      &DeferredService{},
		tlsFPProfileService:  &TLSFingerprintProfileService{},
	}, repo, upstream
}

type quotaCancelOnCloseBody struct {
	io.Reader
	cancel context.CancelFunc
}

func (b *quotaCancelOnCloseBody) Close() error { b.cancel(); return nil }

// Exercise parsing, SSE decoding, policy, persistence and the caller's replay
// boundary together. Closing the consumed response cancels the request before
// Forward applies account policy, without racing the SSE reader.
func forwardQuotaStream(t *testing.T, svc *GatewayService, upstream *queuedHTTPUpstreamStub, a *Account, endpoint, raw string, started, cancelOnClose bool) *ForwardResult {
	t.Helper()
	gin.SetMode(gin.TestMode)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	fixture := "event: error\ndata: " + raw + "\n\n"
	if started {
		fixture = compatMessageStartEvent + compatTextBlockEvents + fixture
	}
	var responseBody io.ReadCloser = io.NopCloser(strings.NewReader(fixture))
	if cancelOnClose {
		responseBody = &quotaCancelOnCloseBody{Reader: strings.NewReader(fixture), cancel: cancel}
	}
	upstream.responses = append(upstream.responses, &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": {"text/event-stream"}, "X-Request-Id": {"quota-fixture"}},
		Body:       responseBody,
	})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	body := []byte(`{"model":"claude-sonnet-4-6","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if endpoint == "responses" {
		body = []byte(`{"model":"claude-sonnet-4-6","stream":true,"input":"hi"}`)
	}
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/"+endpoint, strings.NewReader(string(body))).WithContext(ctx)
	beforeCalls := upstream.callCount
	var result *ForwardResult
	var err error
	switch endpoint {
	case "messages":
		parsed, parseErr := ParseGatewayRequest(NewRequestBodyRef(body), PlatformAnthropic)
		require.NoError(t, parseErr)
		result, err = svc.Forward(ctx, c, a, parsed)
	case "responses":
		result, err = svc.ForwardAsResponses(ctx, c, a, body, nil)
	default:
		result, err = svc.ForwardAsChatCompletions(ctx, c, a, body, nil)
	}
	require.Error(t, err)
	require.Equal(t, beforeCalls+1, upstream.callCount, "semantic stream failure must not replay upstream")
	var failover *UpstreamFailoverError
	if started {
		require.False(t, errors.As(err, &failover), "committed output must not escape as a replayable failure")
		require.NotNil(t, result)
		require.Equal(t, 12, result.Usage.InputTokens)
		require.Contains(t, rec.Body.String(), "hello")
		require.Equal(t, http.StatusOK, rec.Code)
	} else {
		require.ErrorAs(t, err, &failover)
		require.Equal(t, http.StatusForbidden, failover.StatusCode)
		require.JSONEq(t, raw, string(failover.ResponseBody))
		require.Nil(t, result)
		require.Empty(t, rec.Body.String())
		require.False(t, c.Writer.Written())
	}
	if cancelOnClose {
		require.ErrorIs(t, ctx.Err(), context.Canceled)
	}
	return result
}

const quotaWalletError = `{"type":"error","error":{"type":"new_api_error","message":"Insufficient user quota, remaining quota: $-0.07"}}`

func TestSSEStreamError_WalletUsesTemporaryPolicy(t *testing.T) {
	for _, endpoint := range []string{"messages", "chat/completions", "responses"} {
		for _, started := range []bool{false, true} {
			for name, raw := range map[string]string{
				"relay_wallet":    quotaWalletError,
				"Chinese_wallet":  `{"type":"error","error":{"type":"invalid_request_error","message":"用户额度不足, 剩余额度: $-0.07"}}`,
				"account_balance": `{"type":"error","error":{"type":"api_error","message":"Insufficient account balance"}}`,
			} {
				t.Run(endpoint+"/"+name+"/started="+map[bool]string{false: "false", true: "true"}[started], func(t *testing.T) {
					a := quotaStreamAccount(endpoint)
					svc, repo, upstream := quotaStreamService(t, a)
					forwardQuotaStream(t, svc, upstream, a, endpoint, raw, started, false)
					require.Len(t, repo.writes, 1)
					require.Equal(t, a.ID, repo.writes[0].id)
					require.Empty(t, repo.writes[0].model)
					var state TempUnschedState
					require.NoError(t, json.Unmarshal([]byte(repo.writes[0].reason), &state))
					require.Equal(t, http.StatusForbidden, state.StatusCode)
					require.Equal(t, TempUnschedScopeAccount, state.Scope)
					require.WithinDuration(t, time.Now().Add(time.Minute), repo.writes[0].until, 5*time.Second)
					require.True(t, a.Schedulable)
					require.False(t, repo.account.IsSchedulable(), "persisted cooldown excludes future requests")
					require.Zero(t, repo.schedulableWrites)
				})
			}
		}
	}
}

func TestSSEStreamError_WalletPolicyControls(t *testing.T) {
	for _, tc := range []struct {
		name       string
		started    bool
		configure  func(*Account)
		wantWrites int
		wantModel  bool
	}{
		{"off", true, func(a *Account) { a.Credentials["temp_unschedulable_enabled"] = false }, 0, false},
		{"no_rules", true, func(a *Account) { delete(a.Credentials, "temp_unschedulable_rules") }, 0, false},
		{"legacy_after_output", true, func(a *Account) { delete(quotaStreamRule(a), "stream_timing") }, 0, false},
		{"before_rule_after_output", true, func(a *Account) { quotaStreamRule(a)["stream_timing"] = TempUnschedStreamBefore }, 0, false},
		{"before_rule_before_output", false, func(a *Account) { quotaStreamRule(a)["stream_timing"] = TempUnschedStreamBefore }, 1, false},
		{"legacy_before_output", false, func(a *Account) { delete(quotaStreamRule(a), "stream_timing") }, 1, false},
		{"pool_default", true, func(a *Account) { a.Credentials["pool_mode"] = true; delete(a.Credentials, "temp_unschedulable_rules") }, 0, false},
		{"pool_explicit_rule", true, func(a *Account) { a.Credentials["pool_mode"] = true }, 1, false},
		{"custom_code_excludes_403", true, func(a *Account) {
			a.Credentials["custom_error_codes_enabled"] = true
			a.Credentials["custom_error_codes"] = []any{float64(429)}
		}, 0, false},
		{"custom_code_includes_403", true, func(a *Account) {
			a.Credentials["custom_error_codes_enabled"] = true
			a.Credentials["custom_error_codes"] = []any{float64(403)}
		}, 1, false},
		{"wrong_status", true, func(a *Account) { quotaStreamRule(a)["error_code"] = float64(500) }, 0, false},
		{"wrong_keyword", true, func(a *Account) { quotaStreamRule(a)["keywords"] = []any{"unrelated"} }, 0, false},
		{"model_scope", true, func(a *Account) { quotaStreamRule(a)["scope"] = TempUnschedScopeModel }, 1, true},
		{"default_scope", true, func(a *Account) { delete(quotaStreamRule(a), "scope") }, 1, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := quotaStreamAccount("chat/completions")
			tc.configure(a)
			svc, repo, upstream := quotaStreamService(t, a)
			forwardQuotaStream(t, svc, upstream, a, "chat/completions", quotaWalletError, tc.started, false)
			require.Len(t, repo.writes, tc.wantWrites)
			if tc.wantModel {
				require.Equal(t, "claude-sonnet-4-6", repo.writes[0].model)
				require.Nil(t, repo.account.TempUnschedulableUntil)
			}
			require.True(t, a.Schedulable)
			require.Zero(t, repo.schedulableWrites)
		})
	}
}

func TestSSEStreamError_WindowQuotaDoesNotBecomeWallet(t *testing.T) {
	for _, message := range []string{
		"今日额度已用尽", "本周额度已用尽", "本月额度已用尽", "模型额度已用尽", "额度已用尽", "insufficient_quota",
		"今日用户额度不足", "Monthly insufficient user quota", "Insufficient user quota for this model", "Weekly user quota exhausted",
		"prompt is too long", "tools: unexpected schema",
	} {
		t.Run(message, func(t *testing.T) {
			raw, err := json.Marshal(map[string]any{"type": "error", "error": map[string]string{"type": "new_api_error", "message": message}})
			require.NoError(t, err)
			a := quotaStreamAccount("messages")
			svc, repo, upstream := quotaStreamService(t, a)
			forwardQuotaStream(t, svc, upstream, a, "messages", string(raw), true, false)
			require.Zero(t, repo.attempts)
			require.True(t, a.Schedulable)
			require.Zero(t, repo.schedulableWrites)
		})
	}
}

func TestSSEStreamError_CancelledPersistenceRetriesAfterFailure(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		name := "database_error"
		if timeout {
			name = "database_timeout"
		}
		t.Run(name, func(t *testing.T) {
			a := quotaStreamAccount("messages")
			svc, repo, upstream := quotaStreamService(t, a)
			repo.failFirst = errors.New("database unavailable")
			repo.timeoutFirst = timeout
			for attempt := 1; attempt <= 2; attempt++ {
				forwardQuotaStream(t, svc, upstream, a, "messages", quotaWalletError, true, true)
				require.Equal(t, attempt, repo.attempts, "same in-flight account remains retryable")
				require.True(t, a.Schedulable)
				require.Nil(t, a.TempUnschedulableUntil, "failed persistence must not poison the in-flight snapshot")
				require.Error(t, repo.contexts[attempt-1].Err(), "policy context is released on return")
				if attempt == 1 {
					require.Empty(t, repo.writes)
					require.Nil(t, repo.account.TempUnschedulableUntil)
				}
			}
			require.Len(t, repo.writes, 1)
			require.False(t, repo.account.IsSchedulable())
			require.Zero(t, repo.schedulableWrites)
		})
	}
}

func TestSSEStreamError_WalletHonoursTriggerCount(t *testing.T) {
	a := quotaStreamAccount("messages")
	quotaStreamRule(a)["trigger_count"] = float64(2)
	svc, repo, upstream := quotaStreamService(t, a)
	for attempt := 1; attempt <= 2; attempt++ {
		forwardQuotaStream(t, svc, upstream, a, "messages", quotaWalletError, true, false)
		require.Len(t, repo.writes, attempt-1)
	}
	var state TempUnschedState
	require.NoError(t, json.Unmarshal([]byte(repo.writes[0].reason), &state))
	require.EqualValues(t, 2, state.TriggerCount)
	require.EqualValues(t, 2, state.TriggerThreshold)
	require.Zero(t, repo.schedulableWrites)
}

func TestSSEStreamError_CooldownRecoveryPreservesManualPause(t *testing.T) {
	for _, manualPause := range []bool{false, true} {
		a := quotaStreamAccount("messages")
		svc, repo, upstream := quotaStreamService(t, a)
		// An administrator can pause the persisted account while this request
		// still holds its schedulable snapshot.
		repo.beforeWrite = func() { repo.account.Schedulable = !manualPause }
		forwardQuotaStream(t, svc, upstream, a, "messages", quotaWalletError, true, false)
		require.False(t, repo.account.IsSchedulable())
		require.NoError(t, svc.rateLimitService.ClearTempUnschedulable(context.Background(), a.ID))
		require.Equal(t, !manualPause, repo.account.IsSchedulable())
		require.Equal(t, !manualPause, repo.account.Schedulable)
		require.True(t, a.Schedulable, "stale request object must not own the manual switch")
		require.Zero(t, repo.schedulableWrites)
	}
}
