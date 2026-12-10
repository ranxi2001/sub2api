package poolguard

import (
	"context"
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
