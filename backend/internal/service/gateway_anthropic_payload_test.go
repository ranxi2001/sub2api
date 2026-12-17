//go:build unit

package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestAnthropicPayloadPassiveUsage(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, tc := range []struct {
		name, body    string
		unknown       bool
		input, output int
	}{
		{"missing", "data: invalid\r\n\r\n", true, 0, 0},
		{"explicit_zero", "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":0,\"output_tokens\":0}}}\n\n", false, 0, 0},
		{"measured_without_terminal", "data: {\"type\":\"message_start\",\"message\":{\"usage\":{\"input_tokens\":11,\"output_tokens\":0}}}\r\n\r\ndata: {\"type\":\"message_delta\",\"usage\":{\"output_tokens\":7}}\r\n\r\n", false, 11, 7},
		{"multiline", "data: {\"type\":\"message_start\",\n" + "data: \"message\":{\"usage\":{\"input_tokens\":3,\"output_tokens\":2}}}\n\n", false, 3, 2},
		{"over_observation_budget", "data: " + strings.Repeat("x", anthropicPayloadObservationLimit+1) + "\n\n", true, 0, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Request = httptest.NewRequest(http.MethodPost, "/v1/messages", nil)
			resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(tc.body))}
			svc := &GatewayService{}
			result, err := svc.relayAnthropicPayload(c.Request.Context(), resp, c, &Account{}, true, time.Now())
			require.NoError(t, err)
			require.Equal(t, tc.body, rec.Body.String())
			require.Equal(t, tc.unknown, result.usageUnavailable)
			require.Equal(t, tc.input, result.usage.InputTokens)
			require.Equal(t, tc.output, result.usage.OutputTokens)
		})
	}
}

type failedPayloadWriter struct {
	gin.ResponseWriter
	writes int
}

func (w *failedPayloadWriter) Write([]byte) (int, error) {
	w.writes++
	return 0, io.ErrClosedPipe
}

func TestAnthropicPayloadNonStreamWriteFailureStillReadsFinalUsage(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	w := &failedPayloadWriter{ResponseWriter: c.Writer}
	c.Writer = w
	reader := io.MultiReader(strings.NewReader(`{"type":"message",`), strings.NewReader(`"usage":{"input_tokens":11,"output_tokens":7}}`))
	resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Body: io.NopCloser(reader)}
	clientCtx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result, err := (&GatewayService{}).relayAnthropicPayloadWithDrain(t.Context(), clientCtx, cancel, resp, c, &Account{}, false, time.Now())
	require.NoError(t, err)
	require.ErrorIs(t, clientCtx.Err(), context.Canceled)
	require.Equal(t, 1, w.writes)
	require.True(t, result.clientDisconnect)
	require.True(t, result.passthroughUsage.complete())
	require.Equal(t, 11, result.usage.InputTokens)
	require.Equal(t, 7, result.usage.OutputTokens)
}

func TestAnthropicPayloadPartialAndExplicitZero(t *testing.T) {
	for _, tc := range []struct {
		name, data            string
		stream, any, complete bool
		input, output, cache  *int
	}{
		{name: "unknown", data: `{"usage":null}`},
		{name: "aliases_are_not_native_totals", data: `{"usage":{"prompt_tokens":10,"completion_tokens":2,"cached_tokens":7}}`},
		{name: "input_only", data: `{"usage":{"input_tokens":11}}`, any: true, input: payloadCount(11)},
		{name: "output_only", data: `{"usage":{"output_tokens":7}}`, any: true, output: payloadCount(7)},
		{name: "cache_only", data: `{"usage":{"cache_read_input_tokens":17}}`, any: true, cache: payloadCount(17)},
		{name: "explicit_zero", data: `{"usage":{"input_tokens":0,"output_tokens":0}}`, any: true, complete: true, input: payloadCount(0), output: payloadCount(0)},
		{name: "start_zero_is_partial", stream: true, data: `{"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":0}}}`, any: true, input: payloadCount(11), output: payloadCount(0)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			observer := &anthropicPayloadObserver{}
			observer.observe([]byte(tc.data), tc.stream)
			require.Equal(t, tc.any, observer.observed.any())
			require.Equal(t, tc.complete, observer.observed.complete())
			require.Equal(t, tc.input, observer.observed.Input)
			require.Equal(t, tc.output, observer.observed.Output)
			require.Equal(t, tc.cache, observer.observed.CacheRead)
			if tc.cache != nil {
				require.Equal(t, *tc.cache, observer.usage.CacheReadInputTokens)
			}
		})
	}
	observer := &anthropicPayloadObserver{}
	observer.observe([]byte(`{"type":"message_start","message":{"usage":{"input_tokens":11,"output_tokens":3}}}`), true)
	observer.observe([]byte(`{"type":"message_delta","usage":{"output_tokens":0}}`), true)
	require.True(t, observer.observed.complete())
	require.Zero(t, observer.usage.OutputTokens, "explicit zero replaces prior output without terminal gating")
}
func payloadCount(n int) *int { return &n }

func TestAnthropicPayloadInvalidNativeMetering(t *testing.T) {
	maxCount := int(^uint(0) >> 1)
	for _, field := range []string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens", "ephemeral_5m_input_tokens", "ephemeral_1h_input_tokens"} {
		for _, invalid := range []string{"-7", `"7"`, "true", "false", "null", "1.5", "1.0000000000000000001", strconv.FormatUint(uint64(maxCount)+1, 10), "1e999999999", "NaN", "Infinity"} {
			t.Run(field+"/"+invalid, func(t *testing.T) {
				member := fmt.Sprintf(`%q:%s`, field, invalid)
				if strings.HasPrefix(field, "ephemeral_") {
					member = `"cache_creation":{` + member + `}`
				}
				// Duplicates deliberately ensure a valid prior value within a
				// single record cannot hide an invalid-present native counter.
				body := `{"usage":{"input_tokens":10,"output_tokens":2,` + member + `}}`
				o := &anthropicPayloadObserver{}
				o.observe([]byte(body), false)
				require.True(t, o.observed.Invalid)
				require.False(t, o.observed.complete())
				require.GreaterOrEqual(t, o.usage.InputTokens, 0)
				require.GreaterOrEqual(t, o.usage.OutputTokens, 0)
				require.Zero(t, o.usage.CacheReadInputTokens)
				require.Zero(t, o.usage.CacheCreationInputTokens)
				require.Zero(t, o.usage.CacheCreation5mTokens)
				require.Zero(t, o.usage.CacheCreation1hTokens)
				o.observe([]byte(`{"usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":0}}`), false)
				require.True(t, o.observed.Invalid, "a valid later measurement must not clear invalid evidence")
				require.False(t, o.observed.complete())
			})
		}
	}
	duplicate := &anthropicPayloadObserver{}
	duplicate.observe([]byte(`{"usage":{"input_tokens":10,"output_tokens":2},"usage":{"cache_read_input_tokens":-7}}`), false)
	require.True(t, duplicate.observed.Invalid, "duplicate usage node cannot hide a bad native counter")
	require.Equal(t, payloadCount(10), duplicate.observed.Input)
	require.False(t, duplicate.observed.complete())

	for _, cache := range []string{"null", "[]", `"bad"`, "7", "true"} {
		o := &anthropicPayloadObserver{}
		o.observe([]byte(`{"usage":{"input_tokens":10,"output_tokens":2,"cache_creation":`+cache+`}}`), false)
		require.True(t, o.observed.Invalid, cache)
		require.Equal(t, payloadCount(10), o.observed.Input)
		require.Equal(t, payloadCount(2), o.observed.Output)
		require.False(t, o.observed.complete())
	}
}

func TestAnthropicPayloadNativeConsistencyAndProjection(t *testing.T) {
	maxCount := int(^uint(0) >> 1)
	for _, tc := range []struct {
		name, extra       string
		invalid, complete bool
	}{
		{"total_less_than_bucket", `"cache_creation_input_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":3}`, true, false},
		{"total_differs_from_sum", `"cache_creation_input_tokens":6,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`, true, false},
		{"ttl_sum_overflow", fmt.Sprintf(`"cache_creation":{"ephemeral_5m_input_tokens":%d,"ephemeral_1h_input_tokens":1}`, maxCount), true, false},
		{"ledger_sum_overflow", fmt.Sprintf(`"cache_read_input_tokens":%d`, maxCount), true, false},
		{"unknown_total", `"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`, false, false},
		{"unknown_ttl", `"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2}`, false, false},
		{"valid_native", `"cache_read_input_tokens":7,"cache_creation_input_tokens":5,"cache_creation":{"ephemeral_5m_input_tokens":2,"ephemeral_1h_input_tokens":3}`, false, true},
		{"aliases_ignored", `"cached_tokens":99,"prompt_tokens":999,"prompt_cache_hit_tokens":100,"prompt_cache_miss_tokens":200`, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			o := &anthropicPayloadObserver{}
			o.observe([]byte(`{"usage":{"input_tokens":10,"output_tokens":2,`+tc.extra+`}}`), false)
			require.Equal(t, tc.invalid, o.observed.Invalid)
			require.Equal(t, tc.complete, o.observed.complete())
			require.Equal(t, 10, o.usage.InputTokens)
			require.Equal(t, 2, o.usage.OutputTokens)
			if tc.name == "valid_native" {
				require.Equal(t, 7, o.usage.CacheReadInputTokens)
				require.Equal(t, 5, o.usage.CacheCreationInputTokens)
				require.Equal(t, 2, o.usage.CacheCreation5mTokens)
				require.Equal(t, 3, o.usage.CacheCreation1hTokens)
			}
			if tc.name == "unknown_total" {
				require.Nil(t, o.observed.CacheCreation)
				require.Zero(t, o.usage.CacheCreationInputTokens)
				require.Equal(t, payloadCount(2), o.observed.CacheCreation5m)
			}
			if tc.name == "aliases_ignored" {
				require.Nil(t, o.observed.CacheRead)
				require.Zero(t, o.usage.CacheReadInputTokens)
			}
		})
	}
	for _, raw := range []string{"0", "0.0", "0e3", "10", "1e1", "10.000", strconv.Itoa(maxCount)} {
		value, ok := nativeAnthropicCounter(gjson.Parse(raw))
		require.True(t, ok, raw)
		want := 10
		if strings.HasPrefix(raw, "0") {
			want = 0
		}
		if raw == strconv.Itoa(maxCount) {
			want = maxCount
		}
		require.Equal(t, want, value)
	}
	o := &anthropicPayloadObserver{}
	o.observe([]byte(`{"usage":{"input_tokens":0,"output_tokens":0,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"cache_creation":{"ephemeral_5m_input_tokens":0,"ephemeral_1h_input_tokens":0}}}`), false)
	require.True(t, o.observed.complete(), "complete native explicit zeros remain billable")
	require.Equal(t, payloadCount(0), o.observed.CacheRead)
	// The compatibility projection deliberately retains its existing aliases.
	legacy := parseClaudeUsageFromResponseBody([]byte(`{"usage":{"input_tokens":10,"output_tokens":2,"cached_tokens":7}}`))
	require.Equal(t, 7, legacy.CacheReadInputTokens)
}

func TestAnthropicPayloadInvalidMeasurementIsMonotonic(t *testing.T) {
	o := &anthropicPayloadObserver{}
	o.observe([]byte(`{"type":"message_start","message":{"usage":{"input_tokens":10,"cache_read_input_tokens":7,"output_tokens":0}}}`), true)
	o.observe([]byte(`{"type":"message_delta","usage":{"output_tokens":2}}`), true)
	require.True(t, o.observed.complete())
	o.observe([]byte(`{"type":"message_delta","usage":{"cache_read_input_tokens":-7}}`), true)
	require.True(t, o.observed.Invalid)
	require.Equal(t, payloadCount(7), o.observed.CacheRead, "retain genuine prior known partial")
	require.Equal(t, 7, o.usage.CacheReadInputTokens)
	o.observe([]byte(`{"type":"message_delta","usage":{"input_tokens":10,"output_tokens":2,"cache_read_input_tokens":7}}`), true)
	require.False(t, o.observed.complete())
	// RecordUsage must reject invalid metadata even if a caller loses the
	// derived UsageIncomplete flag. Nil dependencies catch any attempted debit.
	err := (&GatewayService{}).RecordUsage(context.Background(), &RecordUsageInput{Result: &ForwardResult{Usage: o.usage, PassthroughUsage: &o.observed}})
	require.Error(t, err)
}

func TestAnthropicPayloadUnknownUsageCannotSettle(t *testing.T) {
	// Nil dependencies deliberately catch any attempt to create a success ledger
	// or debit before the unknown-usage guard.
	svc := &GatewayService{}
	err := svc.RecordUsage(context.Background(), &RecordUsageInput{Result: &ForwardResult{UsageUnavailable: true}})
	require.ErrorContains(t, err, "upstream usage unavailable")

	for _, result := range []*ForwardResult{
		{UsageIncomplete: true, Usage: ClaudeUsage{InputTokens: 11}, PassthroughUsage: &AnthropicPayloadUsage{Input: payloadCount(11)}},
		{UsageIncomplete: true, Usage: ClaudeUsage{CacheReadInputTokens: 17}, PassthroughUsage: &AnthropicPayloadUsage{CacheRead: payloadCount(17)}},
		{UpstreamHTTPStatus: 429, Usage: ClaudeUsage{InputTokens: 11, OutputTokens: 7}},
	} {
		require.Error(t, svc.RecordUsage(context.Background(), &RecordUsageInput{Result: result}))
	}

	cache := newMemInflightCache(1)
	billing := newInflightSvc(t, cache, 60)
	reservation, err := billing.ReserveInflight(context.Background(), &User{ID: 1}, nil, nil, 0.9)
	require.NoError(t, err)
	require.NotNil(t, reservation)
	reservation.HoldUntilExpiry()
	reservation.HandlerDone()
	require.Equal(t, 1, cache.count(), "unknown metering must not release reserved headroom as settled")
	_, err = billing.ReserveInflight(context.Background(), &User{ID: 1}, nil, nil, 0.9)
	require.ErrorIs(t, err, ErrInsufficientBalance)
}
