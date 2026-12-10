package poolguard

import (
	"context"
	"fmt"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestPolicyThresholdAndLegacy(t *testing.T) {
	p, err := Parse(nil)
	require.NoError(t, err)
	require.False(t, p.Enabled)
	p = Policy{Enabled: true, Threshold: 90, WindowMinutes: 5, MinSamples: 20}
	require.False(t, p.Breached(Evidence{Ready: true, Total: 19, Failures: 19}))
	require.False(t, p.Breached(Evidence{Ready: true, Total: 20, Failures: 17}))
	require.True(t, p.Breached(Evidence{Ready: true, Total: 20, Failures: 18}))
	require.False(t, p.Breached(Evidence{Ready: false, Total: 20, Failures: 20}))
	for _, raw := range []any{map[string]any{"enabled": true}, map[string]any{"enabled": true, "threshold_percent": 100.01, "window_minutes": 5, "min_samples": 20}, map[string]any{"enabled": true, "threshold_percent": 90, "window_minutes": 0, "min_samples": 20}} {
		_, err = Parse(raw)
		require.Error(t, err)
	}
	require.NotEqual(t, p.Fingerprint("old"), p.Fingerprint("new"))
}
func TestSharedWindowDedupRecoveryAndGap(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now()
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	a, b := NewStore(client, "ledger"), NewStore(client, "ledger")
	ctx := context.Background()
	require.NoError(t, a.Record(ctx, 7, "generation1", "a", true, false))
	require.NoError(t, b.Record(ctx, 7, "generation1", "a", true, false))
	require.NoError(t, b.Record(ctx, 7, "generation1", "b", false, false))
	e, err := a.Snapshot(ctx, 7, "generation1", 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(1), e.Failures)
	require.True(t, e.Ready)
	e, err = a.Snapshot(ctx, 7, "generation2", 5)
	require.NoError(t, err)
	require.Zero(t, e.Total)
	e, err = NewStore(client, "other-ledger").Snapshot(ctx, 7, "generation1", 5)
	require.NoError(t, err)
	require.Zero(t, e.Total)
	require.NoError(t, a.Record(ctx, 7, "generation1", "", false, true))
	e, err = b.Snapshot(ctx, 7, "generation1", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	srv.SetTime(now.Add(6 * time.Minute))
	e, err = b.Snapshot(ctx, 7, "generation1", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Zero(t, e.Total)
	srv.Close()
	_, err = a.Snapshot(ctx, 7, "generation1", 5)
	require.Error(t, err)
}
func TestObserverPreservesPayloadAndFinalOutcome(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
		stream     bool
		want       Outcome
	}{
		{"complete", "data: {\"type\":\"message_stop\"}\n\n", 200, true, Outcome{true, false}},
		{"semantic_error", "data: {\"type\":\"error\",\"error\":{\"type\":\"upstream_error\"}}\n\n", 200, true, Outcome{true, true}},
		{"missing_terminal", "data: {\"type\":\"message_start\"}\n\n", 200, true, Outcome{true, true}},
		{"invalid_request", "data: {\"type\":\"error\",\"error\":{\"type\":\"invalid_request_error\"}}\n\n", 200, true, Outcome{}},
		{"unavailable", `{"error":{"message":"No available accounts"}}`, 503, false, Outcome{true, true}},
		{"rate_limited", `{"error":{}}`, 429, false, Outcome{true, true}},
		{"parameter", `{"error":{"type":"invalid_request_error"}}`, 400, false, Outcome{}},
		{"nonstream", `{"type":"message","content":[],"stop_reason":"end_turn"}`, 200, false, Outcome{true, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var outcomes []Outcome
			b := ObserveBody(io.NopCloser(strings.NewReader(tc.body)), context.Background(), tc.status, tc.stream, "messages", nil, func(o Outcome) { outcomes = append(outcomes, o) })
			actual, err := io.ReadAll(b)
			require.NoError(t, err)
			require.NoError(t, b.Close())
			require.Equal(t, tc.body, string(actual))
			require.Equal(t, []Outcome{tc.want}, outcomes)
		})
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var result Outcome
	b := ObserveBody(io.NopCloser(strings.NewReader("partial")), ctx, 200, true, "messages", nil, func(o Outcome) { result = o })
	_, err := io.ReadAll(b)
	require.NoError(t, err)
	require.NoError(t, b.Close())
	require.False(t, result.Known)
}

func TestSharedStorePrunesSelectedWindowBeforeCapacity(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now()
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	defer func() { _ = client.Close() }()
	s := NewStore(client, "fixture")
	ctx := context.Background()
	require.NoError(t, s.Record(ctx, 1, "v", "expired", true, false, 5))
	srv.SetTime(now.Add(6 * time.Minute))
	require.NoError(t, s.Record(ctx, 1, "v", "fresh", false, false, 5))
	require.Equal(t, int64(1), client.ZCard(ctx, s.key(1, "v")).Val())
	e, err := s.Snapshot(ctx, 1, "v", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Equal(t, int64(1), e.Total)
	require.Zero(t, e.Failures)
}

func TestObserverAuthenticationPrecedesGenericRequestType(t *testing.T) {
	for _, protocol := range []string{"messages", "responses", "chat", "gemini"} {
		for _, stream := range []bool{false, true} {
			for _, tc := range []struct {
				name, body string
				status     int
				want       Outcome
			}{
				{"invalid_key_401", `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key"}}`, 401, Outcome{true, true}},
				{"invalid_key_403", `{"error":{"type":"invalid_request_error","code":"invalid_api_key","message":"Incorrect API key"}}`, 403, Outcome{true, true}},
				{"generic_type_401", `{"error":{"type":"invalid_request_error"}}`, 401, Outcome{true, true}},
				{"auth_type_403", `{"error":{"type":"authentication_error"}}`, 403, Outcome{true, true}},
				{"permission_type_403", `{"error":{"type":"permission_error"}}`, 403, Outcome{true, true}},
				{"permission_safety_403", `{"error":{"type":"permission_error","code":"content_policy_violation"}}`, 403, Outcome{}},
				{"permission_context_403", `{"error":{"type":"permission_error","code":"context_length_exceeded"}}`, 403, Outcome{}},
				{"permission_parameter_403", `{"error":{"type":"permission_error","code":"unsupported_parameter"}}`, 403, Outcome{}},
				{"auth_moderation_403", `{"error":{"type":"authentication_error","code":"moderation_blocked"}}`, 403, Outcome{}},
				{"quota_403", `{"error":{"type":"invalid_request_error","code":"insufficient_quota"}}`, 403, Outcome{true, true}},
				{"balance_403", `{"error":{"type":"invalid_request_error","code":"insufficient_balance"}}`, 403, Outcome{true, true}},
				{"generic_type_403", `{"error":{"type":"invalid_request_error"}}`, 403, Outcome{}},
				{"forbidden_403", `{"error":{"type":"forbidden"}}`, 403, Outcome{}},
				{"message_only_403", `{"error":{"message":"Incorrect API key"}}`, 403, Outcome{}},
				{"malformed_403", `{"error":{"type":"invalid_request_error","code":"invalid_api_key"}`, 403, Outcome{}},
				{"arbitrary_400", `{"error":{"type":"upstream_error"}}`, 400, Outcome{}},
				{"key_label_400", `{"error":{"type":"invalid_request_error","code":"invalid_api_key"}}`, 400, Outcome{}},
				{"parameter_400", `{"error":{"type":"invalid_request_error","code":"unsupported_parameter"}}`, 400, Outcome{}},
				{"context_403", `{"error":{"type":"invalid_request_error","code":"context_length_exceeded"}}`, 403, Outcome{}},
				{"safety_403", `{"error":{"type":"invalid_request_error","code":"safety_violation"}}`, 403, Outcome{}},
				{"context_502", `{"error":{"code":"context_length_exceeded"}}`, 502, Outcome{}},
			} {
				t.Run(fmt.Sprintf("%s/stream=%t/%s", protocol, stream, tc.name), func(t *testing.T) {
					var got []Outcome
					body := ObserveBody(io.NopCloser(strings.NewReader(tc.body)), context.Background(), tc.status, stream, protocol, nil, func(o Outcome) { got = append(got, o) })
					forwarded, err := io.ReadAll(body)
					require.NoError(t, err)
					require.NoError(t, body.Close())
					require.Equal(t, tc.body, string(forwarded))
					require.Equal(t, []Outcome{tc.want}, got)
				})
			}
		}
	}
}

func TestSharedGapFencesScopeOverflowAndWindowRecovery(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now()
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	writer, reader := NewStore(client, "ledger"), NewStore(client, "ledger")
	ctx := context.Background()
	require.NoError(t, writer.Record(ctx, 7, "old", "failed", true, false, 5))
	require.NoError(t, writer.MarkGaps(ctx, []Gap{{Account: 7, Version: "old"}}, false))
	e, err := reader.Snapshot(ctx, 7, "old", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	require.Equal(t, int64(1), e.Total, "a missing event is never a denominator sample")
	for _, scope := range []struct {
		store   *Store
		account int64
		version string
	}{
		{reader, 8, "old"},
		{reader, 7, "recovered"},
		{NewStore(client, "another-ledger"), 7, "old"},
	} {
		e, err = scope.store.Snapshot(ctx, scope.account, scope.version, 5)
		require.NoError(t, err)
		require.True(t, e.Ready)
	}
	// A load failure has no safe version; it fences this account across versions.
	require.NoError(t, writer.MarkGaps(ctx, []Gap{{Account: 7}}, false))
	e, err = reader.Snapshot(ctx, 7, "recovered", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	gaps := make([]Gap, 4097)
	for i := range gaps {
		gaps[i] = Gap{Account: int64(i + 100)}
	}
	require.NoError(t, writer.MarkGaps(ctx, gaps, false))
	require.LessOrEqual(t, client.ZCard(ctx, writer.gapKey()).Val(), int64(4096))
	e, err = reader.Snapshot(ctx, 99999, "v", 5)
	require.NoError(t, err)
	require.False(t, e.Ready, "shared capacity overflow cannot look like complete evidence")
	srv.SetTime(now.Add(6 * time.Minute))
	e, err = reader.Snapshot(ctx, 99999, "v", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	e, err = reader.Snapshot(ctx, 99999, "v", 60)
	require.NoError(t, err)
	require.False(t, e.Ready, "longer policies keep their full window fence")
	srv.SetTime(now.Add(61 * time.Minute))
	e, err = reader.Snapshot(ctx, 99999, "v", 60)
	require.NoError(t, err)
	require.True(t, e.Ready)
	srv.FastForward(62 * time.Minute)
	require.Empty(t, srv.Keys(), "gap and evidence keys retain bounded TTLs")
}

func TestObserverAuthenticationCompletenessAndCancellation(t *testing.T) {
	payload := `{"error":{"type":"invalid_request_error","code":"invalid_api_key"}}`
	for _, tc := range []struct {
		name, body         string
		status             int
		complete, canceled bool
		want               Outcome
	}{
		{"partial_403", payload, 403, false, false, Outcome{}},
		{"partial_401", payload, 401, false, false, Outcome{true, true}},
		{"oversized_403", payload + strings.Repeat(" ", observationLimit), 403, true, false, Outcome{}},
		{"canceled_401", payload, 401, true, true, Outcome{}},
		{"canceled_403", payload, 403, true, true, Outcome{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if tc.canceled {
				cancel()
			}
			var got []Outcome
			body := ObserveBody(io.NopCloser(strings.NewReader(tc.body)), ctx, tc.status, false, "responses", nil, func(o Outcome) { got = append(got, o) })
			if tc.complete {
				forwarded, err := io.ReadAll(body)
				require.NoError(t, err)
				require.Equal(t, tc.body, string(forwarded))
			} else {
				_, err := body.Read(make([]byte, len(tc.body)))
				require.NoError(t, err) // complete bytes without EOF are still partial evidence
			}
			require.NoError(t, body.Close())
			require.Equal(t, []Outcome{tc.want}, got)
		})
	}
}

func TestSharedPreparedWriteCannotEraseAnotherUncertainOutcome(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now()
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	writer, reader := NewStore(client, "ledger"), NewStore(client, "ledger")
	ctx := context.Background()
	require.NoError(t, writer.PrepareRecord(ctx, 7, "v", "lost"))
	require.NoError(t, writer.PrepareRecord(ctx, 7, "v", "complete"))
	require.NoError(t, writer.Record(ctx, 7, "v", "complete", true, false, 5))
	e, err := reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	require.Equal(t, int64(1), e.Total)
	require.Equal(t, int64(1), e.Failures)
	require.NoError(t, writer.Record(ctx, 7, "v", "lost", false, false, 5))
	e, err = reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(1), e.Failures)
	require.NoError(t, writer.PrepareRecord(ctx, 7, "v", "abandoned"))
	srv.SetTime(now.Add(6 * time.Minute))
	e, err = reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.Zero(t, e.Total)
}

type advancingSnapshotRedis struct {
	redis.UniversalClient
	advance func()
}

func (r *advancingSnapshotRedis) Eval(ctx context.Context, script string, keys []string, args ...any) *redis.Cmd {
	result := r.UniversalClient.Eval(ctx, script, keys, args...)
	if r.advance != nil {
		r.advance()
		r.advance = nil
	}
	return result
}

func TestSnapshotGapUsesCountWindowAcrossClockBoundary(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now().Truncate(time.Millisecond)
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	writer := NewStore(client, "boundary")
	require.NoError(t, writer.Record(ctx, 7, "v", "failed", true, false, 5))
	require.NoError(t, writer.MarkGaps(ctx, []Gap{{Account: 7, Version: "v"}}, false))
	srv.SetTime(now.Add(5 * time.Minute))
	reader := NewStore(&advancingSnapshotRedis{UniversalClient: client, advance: func() {
		srv.SetTime(now.Add(5*time.Minute + time.Millisecond))
	}}, "boundary")
	e, err := reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.Equal(t, int64(1), e.Total)
	require.Equal(t, now.UnixMilli(), e.StartMS)
	require.False(t, e.Ready, "the retained sample still shares its window with the gap")
	e, err = reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.Zero(t, e.Total)
	require.True(t, e.Ready, "both the sample and gap age out on the next snapshot")
}

func TestGapPublicationFencesAllAccountsAndKeepsOtherPublisher(t *testing.T) {
	srv := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	writer, reader := NewStore(client, "ledger"), NewStore(client, "ledger")
	require.NoError(t, writer.BeginGapPublication(ctx, "first"))
	require.NoError(t, writer.BeginGapPublication(ctx, "second"))
	require.NoError(t, writer.EndGapPublication(ctx, "first"))
	e, err := reader.Snapshot(ctx, 99, "v", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	require.NoError(t, writer.EndGapPublication(ctx, "second"))
	e, err = reader.Snapshot(ctx, 99, "v", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
}

func TestAuthenticationTypeDoesNotOverrideContextMatcher(t *testing.T) {
	payload := `{"error":{"type":"permission_error","message":"request too large"}}`
	var got Outcome
	body := ObserveBody(io.NopCloser(strings.NewReader(payload)), context.Background(), 403, false, "messages", func(status int, data []byte) bool {
		return status == 403 && strings.Contains(string(data), "request too large")
	}, func(out Outcome) { got = out })
	_, err := io.ReadAll(body)
	require.NoError(t, err)
	require.NoError(t, body.Close())
	require.False(t, got.Known)
}
