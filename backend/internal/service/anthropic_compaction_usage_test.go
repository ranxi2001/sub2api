//go:build unit

package service

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

const compactionFixtureModel = "claude-opus-5-5"

// Sanitized upstream captures: real token counters, compaction steps, SSE
// ordering and JSON padding, with opaque and user-visible content replaced.
func compactionFixture(t *testing.T, name string) string {
	t.Helper()
	body, err := os.ReadFile("testdata/anthropic_compaction/" + name)
	require.NoError(t, err)
	return string(body)
}

func compactionTestResponse(body string, stream bool) (*gin.Context, *httptest.ResponseRecorder, *http.Response) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
	contentType := "application/json"
	if stream {
		contentType = "text/event-stream"
	}
	return c, rec, &http.Response{
		StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {contentType}},
		Body: io.NopCloser(strings.NewReader(body)),
	}
}

func TestAnthropicCompactionMessagesBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name        string
		passthrough bool
		stream      bool
	}{
		{"standard_json", false, false}, {"standard_sse", false, true},
		{"passthrough_json", true, false}, {"passthrough_sse", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file, input, output := "message.json", 112255+284, 207+52
			if tc.stream {
				file, input, output = "stream.sse", 112255+317, 240+61
			}
			body := compactionFixture(t, file)
			c, rec, resp := compactionTestResponse(body, tc.stream)
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{"anthropic_passthrough": tc.passthrough, "quota_limit": 10.0}}
			upstream := newMinimalGatewayService()
			result := &ForwardResult{RequestID: tc.name, Model: compactionFixtureModel, Stream: tc.stream}
			ctx := c.Request.Context()
			switch {
			case tc.passthrough:
				observed, err := upstream.relayAnthropicPayload(ctx, resp, c, account, tc.stream, time.Now())
				require.NoError(t, err)
				require.False(t, observed.usageUnavailable)
				require.True(t, observed.passthroughUsage.complete())
				require.Equal(t, body, rec.Body.String(), "payload passthrough must preserve bytes")
				result.Usage, result.PassthroughUsage = *observed.usage, observed.passthroughUsage
			case tc.stream:
				observed, err := upstream.handleStreamingResponse(ctx, resp, c, account, time.Now(), compactionFixtureModel, compactionFixtureModel, false)
				require.NoError(t, err)
				result.Usage = *observed.usage
			default:
				usage, err := upstream.handleNonStreamingResponse(ctx, resp, c, account, compactionFixtureModel, compactionFixtureModel)
				require.NoError(t, err)
				result.Usage = *usage
			}

			repo := &openAIRecordUsageBestEffortLogRepoStub{}
			svc, key := newGatewayRecordUsageServiceWithResolverForTest(repo)
			key.Group.LongContextPricingEnabled = true
			key.Quota, key.RateLimit5h = 10, 1
			ledger := &openAIRecordUsageBillingRepoStub{result: &UsageBillingApplyResult{Applied: true, PlatformQuotaApplied: true}}
			svc.usageBillingRepo = ledger
			billing := &RecordUsageInput{Result: result, APIKey: key, User: &User{ID: 1}, Account: account, APIKeyService: apiKeyQuotaUpdaterStub{}, QuotaPlatform: PlatformAnthropic}
			expected := float64(input)*4e-6 + float64(output)*20e-6
			quote, err := svc.QuoteUsageCost(ctx, billing)
			require.NoError(t, err)
			require.InDelta(t, expected, quote, 1e-12)
			require.NoError(t, svc.RecordUsage(ctx, billing))
			require.NotNil(t, repo.lastLog)
			require.Equal(t, input, repo.lastLog.InputTokens)
			require.Equal(t, output, repo.lastLog.OutputTokens)
			require.InDelta(t, expected, repo.lastLog.ActualCost, 1e-12)
			require.NotNil(t, ledger.lastCmd)
			require.Equal(t, input, ledger.lastCmd.InputTokens)
			require.Equal(t, output, ledger.lastCmd.OutputTokens)
			require.InDelta(t, expected, ledger.lastCmd.BalanceCost, 1e-12)
			require.InDelta(t, expected, ledger.lastCmd.APIKeyQuotaCost, 1e-12)
			require.InDelta(t, expected, ledger.lastCmd.APIKeyRateLimitCost, 1e-12)
			require.InDelta(t, expected, ledger.lastCmd.PlatformQuotaCost, 1e-12)
			require.InDelta(t, expected, ledger.lastCmd.AccountQuotaCost, 1e-12)
		})
	}
}

func TestAnthropicCompactionSnapshots(t *testing.T) {
	const start = `{"type":"message_start","message":{"usage":{"input_tokens":112255,"output_tokens":8,"cache_creation_input_tokens":10,"cache_read_input_tokens":19,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":0}}}}`
	const first = `{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":1,"iterations":[{"type":"compaction","input_tokens":20,"output_tokens":2}]}}`
	const last = `{"type":"message_delta","usage":{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"compaction","input_tokens":100,"output_tokens":3,"cache_read_input_tokens":7,"cache_creation_input_tokens":11,"cache_creation":{"ephemeral_5m_input_tokens":4,"ephemeral_1h_input_tokens":7}}]}        }`
	const trailing = `{"type":"message_delta","usage":{"output_tokens":19}}`
	const replaced = `{"type":"message_delta","usage":{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"message","input_tokens":0,"output_tokens":0}]}}`

	for name, observe := range map[string]func([]string) ClaudeUsage{
		"native_passthrough": func(frames []string) ClaudeUsage {
			var o anthropicPayloadObserver
			for _, frame := range frames {
				o.observe([]byte(frame), true)
			}
			require.True(t, o.observed.complete())
			return o.usage
		},
		"bedrock_and_openai_native": func(frames []string) ClaudeUsage {
			var u ClaudeUsage
			for _, frame := range frames {
				parseSSEUsagePassthrough(frame, &u)
			}
			return u
		},
		"standard": func(frames []string) ClaudeUsage {
			var u ClaudeUsage
			for _, frame := range frames {
				(&GatewayService{}).parseSSEUsage(frame, &u)
			}
			return u
		},
	} {
		t.Run(name, func(t *testing.T) {
			usage := observe([]string{start, first, last, trailing})
			require.Equal(t, UsageTokens{InputTokens: 100, OutputTokens: 3, CacheReadTokens: 7, CacheCreationTokens: 11, CacheCreation5mTokens: 4, CacheCreation1hTokens: 7}, usage.compactionBillingTotals())
			require.Equal(t, UsageTokens{}, observe([]string{start, first, replaced}).compactionBillingTotals())
		})
	}
}

func TestAnthropicCompactionNoCompactionKeepsExistingUsage(t *testing.T) {
	usage := parseClaudeUsageFromResponseBody([]byte(`{"usage":{"input_tokens":17,"output_tokens":27,"cache_read_input_tokens":5,"iterations":[{"type":"message","input_tokens":17,"output_tokens":27},{"type":"advisor_message","input_tokens":499},{"type":"fallback_message","output_tokens":299}]}}`))
	require.Nil(t, usage.compaction)
	require.Equal(t, UsageTokens{InputTokens: 17, OutputTokens: 27, CacheReadTokens: 5}, usage.compactionBillingTotals())
}

func TestAnthropicCompactionUsageCompat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &GatewayService{}
	for _, name := range []string{"responses_stream", "responses_json", "chat_stream", "chat_json"} {
		t.Run(name, func(t *testing.T) {
			c, rec, resp := compactionTestResponse(compactionFixture(t, "stream.sse"), true)
			var result *ForwardResult
			var err error
			model, now := compactionFixtureModel, time.Now()
			switch name {
			case "responses_stream":
				result, err = svc.handleResponsesStreamingResponse(resp, c, model, model, nil, now, apicompat.ResponsesClientToolMapping{})
			case "responses_json":
				result, err = svc.handleResponsesBufferedStreamingResponse(resp, c, model, model, nil, now, apicompat.ResponsesClientToolMapping{})
			case "chat_stream":
				result, err = svc.handleCCStreamingFromAnthropic(resp, c, model, model, nil, now)
			case "chat_json":
				result, err = svc.handleCCBufferedFromAnthropic(resp, c, model, model, nil, now)
			}
			require.NoError(t, err)
			require.Equal(t, UsageTokens{InputTokens: 112255 + 317, OutputTokens: 240 + 61}, result.Usage.compactionBillingTotals())
			require.Equal(t, 317, result.Usage.InputTokens, "projection to clients retains top-level usage")
			require.Equal(t, 61, result.Usage.OutputTokens)
			require.NotContains(t, rec.Body.String(), "112572")
		})
	}
}

func TestAnthropicCompactionLongContextAndCacheBilling(t *testing.T) {
	for _, tc := range []struct {
		name                                       string
		usageJSON                                  string
		want                                       UsageTokens
		inputCost, outputCost, writeCost, readCost float64
		long                                       bool
	}{
		{
			name:      "two short steps with combined prompt over the threshold",
			usageJSON: `{"input_tokens":60000,"output_tokens":5,"cache_read_input_tokens":9,"cache_creation_input_tokens":10,"cache_creation":{"ephemeral_5m_input_tokens":3,"ephemeral_1h_input_tokens":7},"iterations":[{"type":"compaction","input_tokens":60000,"output_tokens":2,"cache_read_input_tokens":11,"cache_creation_input_tokens":25,"cache_creation":{"ephemeral_5m_input_tokens":10,"ephemeral_1h_input_tokens":15}}]}`,
			want:      UsageTokens{InputTokens: 120000, OutputTokens: 7, CacheReadTokens: 20, CacheCreationTokens: 35, CacheCreation5mTokens: 13, CacheCreation1hTokens: 22},
			inputCost: 120000 * 0.1e-6, outputCost: 7 * 0.5e-6, writeCost: 13*0.125e-6 + 22*0.2e-6, readCost: 20 * 0.01e-6,
		},
		{
			name:      "only compression exceeds the threshold including cache reads",
			usageJSON: `{"input_tokens":400,"output_tokens":5,"iterations":[{"type":"compaction","input_tokens":99999,"output_tokens":2,"cache_read_input_tokens":2},{"type":"message","input_tokens":400,"output_tokens":5}]}`,
			want:      UsageTokens{InputTokens: 100399, OutputTokens: 7, CacheReadTokens: 2},
			inputCost: (99999*5 + 400) * 0.1e-6, outputCost: (2*5 + 5) * 0.5e-6, readCost: 2 * 5 * 0.01e-6, long: true,
		},
		{
			name:      "on demand with multiple compression steps",
			usageJSON: `{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"compaction","input_tokens":70000,"output_tokens":2},{"type":"compaction","input_tokens":60000,"output_tokens":3}]}`,
			want:      UsageTokens{InputTokens: 130000, OutputTokens: 5}, inputCost: 130000 * 0.1e-6, outputCost: 5 * 0.5e-6,
		},
		{
			name:      "split verified ordinary message steps too",
			usageJSON: `{"input_tokens":120000,"output_tokens":5,"iterations":[{"type":"compaction","input_tokens":10,"output_tokens":2},{"type":"message","input_tokens":60000,"output_tokens":2},{"type":"message","input_tokens":60000,"output_tokens":3}]}`,
			want:      UsageTokens{InputTokens: 120010, OutputTokens: 7}, inputCost: 120010 * 0.1e-6, outputCost: 7 * 0.5e-6,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const model = "claude-haiku-5-5"
			body := `{"type":"message","stop_reason":"end_turn","usage":` + tc.usageJSON + `}`
			usage := parseClaudeUsageFromResponseBody([]byte(body))
			require.Equal(t, tc.want, usage.compactionBillingTotals())
			var obs anthropicPayloadObserver
			obs.observe([]byte(body), false)
			require.True(t, obs.observed.complete())
			require.Equal(t, tc.want, obs.usage.compactionBillingTotals())

			repo := &openAIRecordUsageBestEffortLogRepoStub{}
			svc, key := newGatewayRecordUsageServiceWithResolverForTest(repo)
			key.Group.LongContextPricingEnabled = true
			result := &ForwardResult{RequestID: tc.name, Model: model, Usage: *usage}
			require.NoError(t, svc.RecordUsage(context.Background(), &RecordUsageInput{
				Result: result, APIKey: key, User: &User{ID: 1}, Account: &Account{ID: 1, Platform: PlatformAnthropic},
			}))
			log := repo.lastLog
			require.NotNil(t, log)
			require.Equal(t, tc.want, UsageTokens{InputTokens: log.InputTokens, OutputTokens: log.OutputTokens, CacheReadTokens: log.CacheReadTokens, CacheCreationTokens: log.CacheCreationTokens, CacheCreation5mTokens: log.CacheCreation5mTokens, CacheCreation1hTokens: log.CacheCreation1hTokens})
			require.InDelta(t, tc.inputCost, log.InputCost, 1e-12)
			require.InDelta(t, tc.outputCost, log.OutputCost, 1e-12)
			require.InDelta(t, tc.writeCost, log.CacheCreationCost, 1e-12)
			require.InDelta(t, tc.readCost, log.CacheReadCost, 1e-12)
			require.Equal(t, tc.long, log.LongContextBillingApplied)
		})
	}
}

func TestAnthropicCompactionBedrockAndOpenAINative(t *testing.T) {
	body := compactionFixture(t, "message.json")
	c, _, resp := compactionTestResponse(body, false)
	gw := &GatewayService{}
	usage, err := gw.handleBedrockNonStreamingResponse(context.Background(), resp, c, &Account{})
	require.NoError(t, err)
	want := UsageTokens{InputTokens: 112255 + 284, OutputTokens: 207 + 52}
	require.Equal(t, want, usage.compactionBillingTotals())
	opusUsage, steps, _ := claudeUsageForOpenAIBilling(usage)
	require.Equal(t, want, opusUsage.billingUsageTokens())
	require.Len(t, steps, 2)
	require.Equal(t, UsageTokens{InputTokens: 284, OutputTokens: 52}, steps[0].billingUsageTokens())
	require.Equal(t, UsageTokens{InputTokens: 112255, OutputTokens: 207}, steps[1].billingUsageTokens())
}

func TestAnthropicCompactionRejectsOverflowAndInvalidCountersInPassthrough(t *testing.T) {
	for _, n := range []string{"-1", "1.5", "\"10\"", "2147483646", "9223372036854775807"} {
		var o anthropicPayloadObserver
		o.observe([]byte(`{"usage":{"input_tokens":2,"output_tokens":1,"iterations":[{"type":"compaction","input_tokens":`+n+`}]}}`), false)
		require.True(t, o.observed.Invalid, n)
		require.False(t, o.observed.complete(), n)
	}
}

func TestAnthropicCompactionFixtureMessageStartIsNotFinal(t *testing.T) {
	body := compactionFixture(t, "stream.sse")
	start := strings.Split(body, "\n\n")[0]
	for _, line := range strings.Split(start, "\n") {
		if data, ok := strings.CutPrefix(line, "data: "); ok {
			require.Equal(t, int64(112255), gjson.Get(data, "message.usage.input_tokens").Int())
			return
		}
	}
	t.Fatal("missing message_start usage")
}

func TestAnthropicCompactionOpenAIGatewayCompat(t *testing.T) {
	gin.SetMode(gin.TestMode)
	svc := &OpenAIGatewayService{}
	for _, name := range []string{"responses_stream", "responses_json", "chat_stream", "chat_json"} {
		t.Run(name, func(t *testing.T) {
			c, rec, resp := compactionTestResponse(compactionFixture(t, "stream.sse"), true)
			var result *OpenAIForwardResult
			var err error
			model, now := compactionFixtureModel, time.Now()
			switch name {
			case "responses_stream":
				result, err = svc.handleResponsesStreamingFromNativeAnthropic(resp, c, model, model, model, nil, now, apicompat.ResponsesClientToolMapping{})
			case "responses_json":
				result, err = svc.handleResponsesBufferedFromNativeAnthropic(resp, c, model, model, model, nil, now, apicompat.ResponsesClientToolMapping{})
			case "chat_stream":
				result, err = svc.handleCCStreamingFromNativeAnthropic(resp, c, model, model, model, nil, now)
			case "chat_json":
				result, err = svc.handleCCBufferedFromNativeAnthropic(resp, c, model, model, model, nil, now)
			}
			require.NoError(t, err)
			require.False(t, result.UsageUnavailable)
			require.Equal(t, UsageTokens{InputTokens: 112255 + 317, OutputTokens: 240 + 61}, result.Usage.billingUsageTokens())
			require.Len(t, result.TurnUsages, 2)
			require.Equal(t, UsageTokens{InputTokens: 317, OutputTokens: 61}, result.TurnUsages[0].billingUsageTokens())
			require.Equal(t, UsageTokens{InputTokens: 112255, OutputTokens: 240}, result.TurnUsages[1].billingUsageTokens())
			require.NotContains(t, rec.Body.String(), "112572")
		})
	}
}

func TestAnthropicCompactionOnDemandStreamWithoutReply(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `event: message_start
data: {"type":"message_start","message":{"id":"msg_compact","model":"claude-opus-5-5","role":"assistant","content":[],"usage":{"input_tokens":112255,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"compaction","content":"redacted-summary"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"input_tokens":0,"output_tokens":0,"iterations":[{"type":"compaction","input_tokens":112255,"output_tokens":240}]}}

event: message_stop
data: {"type":"message_stop"}

`
	c, rec, resp := compactionTestResponse(body, true)
	result, err := newMinimalGatewayService().handleStreamingResponse(context.Background(), resp, c, &Account{ID: 1, Platform: PlatformAnthropic}, time.Now(), compactionFixtureModel, compactionFixtureModel, false)
	require.NoError(t, err)
	require.Contains(t, rec.Body.String(), "event: message_stop")
	require.Equal(t, UsageTokens{InputTokens: 112255, OutputTokens: 240}, result.usage.compactionBillingTotals())
}

func TestAnthropicCompactionPerRequestCardChargesOnce(t *testing.T) {
	ctx := context.Background()
	bs, resolver := newTokenCostTestEnv(t, PlatformAnthropic, []ChannelModelPricing{{
		Platform: PlatformAnthropic, Models: []string{compactionFixtureModel},
		BillingMode: BillingModePerRequest, PerRequestPrice: testPtrFloat64(0.25),
	}}, nil)
	group := &Group{ID: 100, Platform: PlatformAnthropic, LongContextPricingEnabled: true}
	resolved := resolver.Resolve(ctx, PricingInput{Model: compactionFixtureModel, GroupID: &group.ID, Group: group})
	require.Equal(t, BillingModePerRequest, resolved.Mode)
	usage := parseClaudeUsageFromResponseBody([]byte(compactionFixture(t, "message.json")))
	cost, err := bs.calculateAnthropicStepCosts(TokenCostRequest{
		Ctx: ctx, Model: compactionFixtureModel, Group: group, Resolver: resolver, Resolved: resolved,
		Tokens: usage.billingUsageTokens(), RateMultiplier: 1,
	}, *usage)
	require.NoError(t, err)
	require.InDelta(t, 0.25, cost.ActualCost, 1e-12)
}

func TestAnthropicCompactionAntigravityNativeBilling(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := &AntigravityGatewayService{settingService: &SettingService{}}
	for _, stream := range []bool{false, true} {
		name, file := "json", "message.json"
		want := UsageTokens{InputTokens: 112539, OutputTokens: 259}
		if stream {
			name, file = "sse", "stream.sse"
			want = UsageTokens{InputTokens: 112572, OutputTokens: 301}
		}
		t.Run(name, func(t *testing.T) {
			body := compactionFixture(t, file)
			var usage *ClaudeUsage
			if stream {
				c, _, resp := compactionTestResponse(body, true)
				usage = upstream.streamUpstreamResponse(c, resp, time.Now()).usage
			} else {
				usage = upstream.extractClaudeUsage([]byte(body))
			}
			repo := &openAIRecordUsageBestEffortLogRepoStub{}
			svc, key := newGatewayRecordUsageServiceWithResolverForTest(repo)
			require.NoError(t, svc.RecordUsage(context.Background(), &RecordUsageInput{
				Result: &ForwardResult{RequestID: name, Usage: *usage, Model: compactionFixtureModel, Stream: stream},
				APIKey: key, User: &User{ID: 1}, Account: &Account{ID: 1, Platform: PlatformAntigravity, Type: AccountTypeUpstream},
			}))
			require.NotNil(t, repo.lastLog)
			require.Equal(t, want.InputTokens, repo.lastLog.InputTokens)
			require.Equal(t, want.OutputTokens, repo.lastLog.OutputTokens)
			require.InDelta(t, float64(want.InputTokens)*4e-6+float64(want.OutputTokens)*20e-6, repo.lastLog.ActualCost, 1e-12)
		})
	}
}

func TestAnthropicCompactionStreamCacheSplitAndBillingPolicy(t *testing.T) {
	body := compactionFixture(t, "stream.sse")
	const old = `"cache_creation_input_tokens":0,"cache_read_input_tokens":0,"output_tokens":61`
	const replacement = `"cache_creation_input_tokens":5,"cache_read_input_tokens":0,"output_tokens":61`
	body = strings.Replace(body, old, replacement, 1)
	body = strings.Replace(body, `"output_tokens":61,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}`, `"output_tokens":61,"cache_read_input_tokens":0,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":1,"ephemeral_1h_input_tokens":4}`, 1)
	body = strings.Replace(body, `"output_tokens":240,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}`, `"output_tokens":240,"cache_read_input_tokens":0,"cache_creation_input_tokens":7,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":5}`, 1)
	for _, override := range []bool{false, true} {
		name, want5m, want1h := "metered", 3, 9
		if override {
			name, want5m, want1h = "requested_5m", 12, 0
		}
		t.Run(name, func(t *testing.T) {
			c, rec, resp := compactionTestResponse(body, true)
			ctx := c.Request.Context()
			account := &Account{ID: 1, Platform: PlatformAnthropic, Type: AccountTypeAPIKey, Extra: map[string]any{"cache_ttl_billing_from_request": override}}
			observed, err := newMinimalGatewayService().relayAnthropicPayload(ctx, resp, c, account, true, time.Now())
			require.NoError(t, err)
			require.True(t, observed.passthroughUsage.complete())
			require.Equal(t, body, rec.Body.String())
			repo := &openAIRecordUsageBestEffortLogRepoStub{}
			svc, key := newGatewayRecordUsageServiceWithResolverForTest(repo)
			require.NoError(t, svc.RecordUsage(ctx, &RecordUsageInput{
				Result: &ForwardResult{RequestID: name, Usage: *observed.usage, PassthroughUsage: observed.passthroughUsage, Model: compactionFixtureModel, Stream: true},
				APIKey: key, User: &User{ID: 1}, Account: account,
			}))
			require.NotNil(t, repo.lastLog)
			require.Equal(t, 12, repo.lastLog.CacheCreationTokens)
			require.Equal(t, want5m, repo.lastLog.CacheCreation5mTokens)
			require.Equal(t, want1h, repo.lastLog.CacheCreation1hTokens)
			require.InDelta(t, float64(want5m)*5e-6+float64(want1h)*8e-6, repo.lastLog.CacheCreationCost, 1e-12)
		})
	}
}

func TestAnthropicCompactionMalformedSnapshotKeepsLastValidUsage(t *testing.T) {
	body := compactionFixture(t, "stream.sse")
	bad := `event: message_delta
data: {"type":"message_delta","usage":{"input_tokens":317,"output_tokens":61,"iterations":[{"type":"compaction","input_tokens":-1}]}}

`
	body = strings.Replace(body, "event: message_stop", bad+"event: message_stop", 1)
	c, _, resp := compactionTestResponse(body, true)
	result, err := newMinimalGatewayService().handleStreamingResponse(context.Background(), resp, c, &Account{Platform: PlatformAnthropic}, time.Now(), compactionFixtureModel, compactionFixtureModel, false)
	require.NoError(t, err)
	require.Equal(t, UsageTokens{InputTokens: 112572, OutputTokens: 301}, result.usage.compactionBillingTotals())
}

func TestAnthropicCompactionLegacyStreamAndTruncation(t *testing.T) {
	const start = `event: message_start
data: {"type":"message_start","message":{"id":"msg_legacy","model":"claude-opus-5-5","role":"assistant","content":[{"type":"text","text":"reply"}],"usage":{"input_tokens":17,"output_tokens":2}}}

`
	const delta = "event: message_delta\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":9}}\n\n"
	const stop = "event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	for _, tc := range []struct {
		name, tail string
		output     int
		truncated  bool
	}{
		{"start_only", stop, 2, false},
		{"legacy_delta", delta + stop, 9, false},
		{"truncated", "", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body := start + tc.tail
			c, _, resp := compactionTestResponse(body, true)
			result, err := newMinimalGatewayService().handleStreamingResponse(context.Background(), resp, c, &Account{Platform: PlatformAnthropic}, time.Now(), compactionFixtureModel, compactionFixtureModel, false)
			if tc.truncated {
				require.ErrorContains(t, err, "missing terminal event")
			} else {
				require.NoError(t, err)
			}
			require.Nil(t, result.usage.compaction)
			require.Equal(t, UsageTokens{InputTokens: 17, OutputTokens: tc.output}, result.usage.compactionBillingTotals())
			c, rec, resp := compactionTestResponse(body, true)
			passthrough, err := newMinimalGatewayService().relayAnthropicPayload(c.Request.Context(), resp, c, &Account{Platform: PlatformAnthropic}, true, time.Now())
			require.NoError(t, err)
			require.Equal(t, body, rec.Body.String())
			require.Equal(t, tc.output == 9, passthrough.passthroughUsage.complete(), "strict metering still requires final output")
			require.Equal(t, UsageTokens{InputTokens: 17, OutputTokens: tc.output}, passthrough.usage.compactionBillingTotals())
		})
	}
}

func TestAnthropicCompactionOpenAIPerRequestKeepsOriginalTier(t *testing.T) {
	ctx := context.Background()
	bs, resolver := newTokenCostTestEnv(t, PlatformAnthropic, []ChannelModelPricing{{
		Platform: PlatformAnthropic, Models: []string{compactionFixtureModel}, BillingMode: BillingModePerRequest,
		Intervals: []PricingInterval{
			{MinTokens: 0, MaxTokens: testPtrInt(100000), PerRequestPrice: testPtrFloat64(0.25)},
			{MinTokens: 100000, PerRequestPrice: testPtrFloat64(1)},
		},
	}}, nil)
	group := &Group{ID: 100, Platform: PlatformAnthropic, LongContextPricingEnabled: true}
	usage, steps, top := claudeUsageForOpenAIBilling(parseClaudeUsageFromResponseBody([]byte(compactionFixture(t, "message.json"))))
	result := &OpenAIForwardResult{Usage: usage, TurnUsages: steps, anthropicCompactionTop: top}
	svc := &OpenAIGatewayService{billingService: bs, resolver: resolver}
	cost, err := svc.calculateOpenAIRecordUsageTokenCostForResult(ctx, result, &APIKey{Group: group}, compactionFixtureModel, 1, time.Now(), usage.billingUsageTokens(), "", "", nil, false)
	require.NoError(t, err)
	require.InDelta(t, 0.25, cost.ActualCost, 1e-12)
}
