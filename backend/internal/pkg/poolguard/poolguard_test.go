package poolguard

import (
	"context"
	"errors"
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

type trickleReader struct {
	r io.Reader
	n int
}

func (t *trickleReader) Read(p []byte) (int, error) {
	if len(p) > t.n {
		p = p[:t.n]
	}
	return t.r.Read(p)
}

func TestObserverDoneSentinelTerminal(t *testing.T) {
	for _, tc := range []struct {
		name, body, protocol string
		stream, trickle      bool
		want                 Outcome
	}{
		// Streams whose only terminator is [DONE] now complete successfully.
		{"chat_done_only", "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n", "chat", true, false, Outcome{true, false}},
		{"responses_done_only", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\ndata: [DONE]\n\n", "responses", true, false, Outcome{true, false}},
		{"messages_done_only", "data: {\"type\":\"message_start\"}\n\ndata: [DONE]\n\n", "messages", true, false, Outcome{true, false}},
		{"gemini_done_only", "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"hi\"}]}}]}\n\ndata: [DONE]\n\n", "gemini", true, false, Outcome{true, false}},
		{"chat_done_split_reads", "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n", "chat", true, true, Outcome{true, false}},
		// [DONE] does not rescue a stream that reported a failure event.
		{"error_then_done", "data: {\"type\":\"error\",\"error\":{\"type\":\"upstream_error\"}}\n\ndata: [DONE]\n\n", "messages", true, false, Outcome{true, true}},
		// No terminator at all still counts as a missing-terminal failure.
		{"chat_no_terminator", "data: {\"id\":\"chatcmpl-1\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\n", "chat", true, false, Outcome{true, true}},
		// A non-stream body is never an SSE sentinel.
		{"nonstream_done_body", "[DONE]", "chat", false, false, Outcome{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var outcomes []Outcome
			src := io.Reader(strings.NewReader(tc.body))
			if tc.trickle {
				src = &trickleReader{r: src, n: 3}
			}
			b := ObserveBody(io.NopCloser(src), context.Background(), 200, tc.stream, tc.protocol, nil, func(o Outcome) { outcomes = append(outcomes, o) })
			actual, err := io.ReadAll(b)
			require.NoError(t, err)
			require.NoError(t, b.Close())
			require.Equal(t, tc.body, string(actual))
			require.Equal(t, []Outcome{tc.want}, outcomes)
		})
	}
}

// errAfterReader serves its payload, then fails every further Read with err
// instead of io.EOF. It simulates an HTTP/2 response body whose stream is
// cancelled when the gateway closes the body at the terminal event to
// unblock the reader goroutine.
type errAfterReader struct {
	payload []byte
	off     int
	err     error
}

func (r *errAfterReader) Read(p []byte) (int, error) {
	if r.off < len(r.payload) {
		n := copy(p, r.payload[r.off:])
		r.off += n
		return n, nil
	}
	return 0, r.err
}

func (r *errAfterReader) Close() error { return nil }

func TestObserverTerminalSurvivesEarlyClose(t *testing.T) {
	errStreamClosed := errors.New("http2: stream closed")
	for _, tc := range []struct {
		name, body, protocol string
		want                 Outcome
	}{
		// Terminal event observed, then the gateway closes the body and
		// the pending read fails: the gateway's own teardown, not an
		// upstream failure.
		{"responses_completed_then_close_error", "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n", "responses", Outcome{true, false}},
		{"chat_finish_reason_then_close_error", "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\n", "chat", Outcome{true, false}},
		{"messages_stop_then_close_error", "data: {\"type\":\"message_stop\"}\n\n", "messages", Outcome{true, false}},
		{"gemini_finish_then_close_error", "data: {\"candidates\":[{\"finishReason\":\"STOP\"}]}\n\n", "gemini", Outcome{true, false}},
		// The [DONE]-only form fixed for #1395, now also closed early.
		{"done_only_then_close_error", "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":null}]}\n\ndata: [DONE]\n\n", "chat", Outcome{true, false}},
		// True failures keep failing: no terminal event at all, or a
		// failure event before the teardown.
		{"no_terminal_then_close_error", "data: {\"type\":\"response.output_text.delta\",\"delta\":\"hi\"}\n\n", "responses", Outcome{true, true}},
		{"failed_event_then_close_error", "data: {\"type\":\"response.failed\",\"response\":{\"error\":{\"type\":\"upstream_error\"}}}\n\n", "responses", Outcome{true, true}},
		{"error_event_then_close_error", "data: {\"type\":\"error\",\"error\":{\"type\":\"upstream_error\"}}\n\n", "messages", Outcome{true, true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var outcomes []Outcome
			src := &errAfterReader{payload: []byte(tc.body), err: errStreamClosed}
			b := ObserveBody(src, context.Background(), 200, true, tc.protocol, nil, func(o Outcome) { outcomes = append(outcomes, o) })
			actual, err := io.ReadAll(b)
			require.ErrorIs(t, err, errStreamClosed)
			require.NoError(t, b.Close())
			require.Equal(t, tc.body, string(actual))
			require.Equal(t, []Outcome{tc.want}, outcomes)
		})
	}
}

func TestObserverTerminalSurvivesCloseWithoutEOF(t *testing.T) {
	errStreamClosed := errors.New("http2: stream closed")
	// The handler closes the body right after the terminal event, so
	// finish() runs from Close with neither EOF nor a read error.
	for _, tc := range []struct {
		name, body, protocol string
	}{
		{"responses_completed_close", "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n\n", "responses"},
		{"messages_stop_close", "data: {\"type\":\"message_stop\"}\n\n", "messages"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var outcomes []Outcome
			src := &errAfterReader{payload: []byte(tc.body), err: errStreamClosed}
			b := ObserveBody(src, context.Background(), 200, true, tc.protocol, nil, func(o Outcome) { outcomes = append(outcomes, o) })
			buf := make([]byte, len(tc.body))
			n, err := b.Read(buf)
			require.NoError(t, err)
			require.Equal(t, tc.body, string(buf[:n]))
			require.NoError(t, b.Close())
			require.Equal(t, []Outcome{{true, false}}, outcomes)
		})
	}
	// Without a terminal event, an early close stays unknown, not a success.
	var outcomes []Outcome
	src := &errAfterReader{payload: []byte("data: {\"type\":\"message_start\"}\n\n"), err: errStreamClosed}
	b := ObserveBody(src, context.Background(), 200, true, "messages", nil, func(o Outcome) { outcomes = append(outcomes, o) })
	buf := make([]byte, 64)
	_, err := b.Read(buf)
	require.NoError(t, err)
	require.NoError(t, b.Close())
	require.Equal(t, []Outcome{{}}, outcomes)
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

func TestSharedAdmissionReleaseLostOutcomeAndBoundedExpiry(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now().Truncate(time.Millisecond)
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	writer, reader := NewStore(client, "ledger"), NewStore(client, "ledger")
	ctx := context.Background()
	require.NoError(t, writer.Admit(ctx, 7, "one"))
	require.NoError(t, writer.Admit(ctx, 7, "two"))
	require.NoError(t, writer.SettleAdmission(ctx, 7, "one", false))
	e, err := reader.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.False(t, e.Ready, "releasing one caller cannot erase another caller's admission")
	require.Zero(t, e.Total)
	require.NoError(t, writer.SettleAdmission(ctx, 7, "two", true))
	e, err = reader.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.False(t, e.Ready, "a lost observation atomically replaces its intent with a gap")
	srv.SetTime(now.Add(6 * time.Minute))
	e, err = reader.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	require.NoError(t, writer.Admit(ctx, 7, "abandoned"))
	srv.SetTime(now.Add(66 * time.Minute))
	e, err = reader.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.False(t, e.Ready, "an expired lease remains uncertainty for the selected window")
	srv.SetTime(now.Add(72 * time.Minute))
	e, err = reader.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
	e, err = reader.Snapshot(ctx, 7, "generation", 60)
	require.NoError(t, err)
	require.False(t, e.Ready)
	srv.SetTime(now.Add(127 * time.Minute))
	e, err = reader.Snapshot(ctx, 7, "generation", 60)
	require.NoError(t, err)
	require.True(t, e.Ready)
	srv.FastForward(122 * time.Minute)
	require.Empty(t, srv.Keys())
}

func TestSharedAdmissionCapacityOverflowRetainsAccountFence(t *testing.T) {
	srv := miniredis.RunT(t)
	now := time.Now().Truncate(time.Millisecond)
	srv.SetTime(now)
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	store := NewStore(client, "ledger")
	ctx := context.Background()
	seed := make([]redis.Z, 10000)
	for i := range seed {
		seed[i] = redis.Z{Score: float64(now.Add(time.Hour).UnixMilli()), Member: fmt.Sprintf("pending-%d", i)}
	}
	key := store.key(7, "admission")
	require.NoError(t, client.ZAdd(ctx, key+":pending", seed...).Err())
	require.NoError(t, store.Admit(ctx, 7, "overflow"))
	require.Equal(t, int64(10000), client.ZCard(ctx, key+":pending").Val())
	// Even complete loss of retained members must not erase the overflow fence.
	require.NoError(t, client.Del(ctx, key+":pending").Err())
	e, err := store.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.False(t, e.Ready)
	e, err = store.Snapshot(ctx, 8, "generation", 5)
	require.NoError(t, err)
	require.True(t, e.Ready, "admission overflow fences only its account")
	srv.SetTime(now.Add(66 * time.Minute))
	e, err = store.Snapshot(ctx, 7, "generation", 5)
	require.NoError(t, err)
	require.True(t, e.Ready)
}

func TestObserver401And403RequestExclusionMatrix(t *testing.T) {
	for _, status := range []int{401, 403} {
		for _, protocol := range []string{"messages", "responses", "chat", "gemini"} {
			for _, stream := range []bool{false, true} {
				for _, code := range []string{"invalid_argument", "context_length_exceeded", "content_policy_violation", "content_filter", "moderation_blocked", "safety_violation", "model_not_found", "unsupported_parameter", "SAFETY_VIOLATION"} {
					for _, path := range []string{"error", "response.error"} {
						for _, kind := range []string{"authentication_error", "permission_error"} {
							t.Run(fmt.Sprintf("%d/%s/stream=%t/%s/%s/%s", status, protocol, stream, path, kind, code), func(t *testing.T) {
								payload := fmt.Sprintf(`{"error":{"type":%q,"code":%q}}`, kind, code)
								if path == "response.error" {
									payload = `{"error":{"type":"authentication_error"},"response":` + payload + `}`
								}
								var got []Outcome
								body := ObserveBody(io.NopCloser(strings.NewReader(payload)), context.Background(), status, stream, protocol, nil, func(out Outcome) { got = append(got, out) })
								forwarded, err := io.ReadAll(body)
								require.NoError(t, err)
								require.NoError(t, body.Close())
								require.Equal(t, payload, string(forwarded))
								require.Equal(t, []Outcome{{}}, got)
							})
						}
					}
				}
			}
		}
	}
}

func TestObserverAuthenticationContextCredentialAndTruncationMatrix(t *testing.T) {
	for _, status := range []int{401, 403} {
		for _, tc := range []struct {
			name, payload       string
			partial, match      bool
			credential, request bool
		}{
			{name: "ordinary", payload: `{"error":{"type":"forbidden"}}`},
			{name: "generic_request", payload: `{"error":{"type":"invalid_request_error"}}`},
			{name: "invalid_key", payload: `{"error":{"type":"invalid_request_error","code":"invalid_api_key"}}`, credential: true},
			{name: "quota", payload: `{"error":{"type":"invalid_request_error","code":"insufficient_quota"}}`, credential: true},
			{name: "balance", payload: `{"error":{"type":"invalid_request_error","code":"insufficient_balance"}}`, credential: true},
			{name: "auth_type", payload: `{"error":{"type":"authentication_error"}}`, credential: true},
			{name: "context_vetoes_key", payload: `{"error":{"type":"authentication_error","code":"invalid_api_key"}}`, match: true},
			{name: "specific_request_type", payload: `{"error":{"type":"safety_violation"}}`, request: true},
			{name: "truncated_request", payload: `{"error":{"type":"permission_error","code":"safety_violation"}}`, partial: true, match: true},
			{name: "malformed_request", payload: `{"error":{"type":"permission_error","code":"safety_violation"}`, match: true},
		} {
			t.Run(fmt.Sprintf("%d/%s", status, tc.name), func(t *testing.T) {
				var got []Outcome
				matcherCalls := 0
				body := ObserveBody(io.NopCloser(strings.NewReader(tc.payload)), context.Background(), status, false, "messages", func(int, []byte) bool {
					matcherCalls++
					return tc.match
				}, func(out Outcome) { got = append(got, out) })
				if tc.partial {
					_, err := body.Read(make([]byte, len(tc.payload)))
					require.NoError(t, err)
				} else {
					_, err := io.ReadAll(body)
					require.NoError(t, err)
				}
				require.NoError(t, body.Close())
				want := Outcome{}
				invalid := tc.partial || tc.name == "malformed_request"
				if !tc.request && ((status == 401 && (invalid || !tc.match)) || (status == 403 && tc.credential && !tc.match)) {
					want = Outcome{true, true}
				}
				require.Equal(t, []Outcome{want}, got)
				if status == 401 && invalid {
					require.Zero(t, matcherCalls, "incomplete 401 evidence cannot override authentication")
				}
			})
		}
	}
}

func TestSnapshotAdmissionCompletionCannotExposeOldDenominator(t *testing.T) {
	srv := miniredis.RunT(t)
	srv.SetTime(time.Now())
	client := redis.NewClient(&redis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	ctx := context.Background()
	writer := NewStore(client, "completion-race")
	require.NoError(t, writer.Record(ctx, 7, "v", "failure", true, false, 5))
	require.NoError(t, writer.Admit(ctx, 7, "success"))
	reader := NewStore(&advancingSnapshotRedis{UniversalClient: client, advance: func() {
		require.NoError(t, writer.Record(ctx, 7, "v", "success", false, false, 5))
		require.NoError(t, writer.SettleAdmission(ctx, 7, "success", false))
	}}, "completion-race")
	e, err := reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.Equal(t, int64(1), e.Total)
	require.False(t, e.Ready, "completion after count snapshot cannot reveal its stale denominator")
	e, err = reader.Snapshot(ctx, 7, "v", 5)
	require.NoError(t, err)
	require.Equal(t, int64(2), e.Total)
	require.Equal(t, int64(1), e.Failures)
	require.True(t, e.Ready)
}
