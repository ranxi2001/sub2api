package transporttrace

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestNormalizeHost(t *testing.T) {
	t.Parallel()

	cases := []struct {
		in   string
		want string
	}{
		{"hk.example.com", "hk.example.com"},
		{"HK.EXAMPLE.COM:443", "hk.example.com"},
		{"api.example.com:80", "api.example.com"},
		{"hk.example.com, api.example.com", "hk.example.com"},
		{"api.example.com:8443", "api.example.com:8443"},
		{"example.com.", "example.com"},
		{"127.0.0.1:8080", "127.0.0.1:8080"},
		{"[::1]:8080", "[::1]:8080"},
		{"[::1]:443", "::1"},
		{"", ""},
		{"   ", ""},
		{"bad host/path", ""},
		{"evil.com;color:red", ""},
		{"bad:notaport", ""},
		{"bad:99999", ""},
		{"-bad.example.com", ""},
		{strings.Repeat("a", 260) + ".com", ""},
	}
	for _, tc := range cases {
		require.Equal(t, tc.want, NormalizeHost(tc.in), tc.in)
	}
}

func TestExtractInboundHostRespectsForwardedTrust(t *testing.T) {
	t.Parallel()

	req := httptest.NewRequest(http.MethodPost, "https://api.example.com/v1/responses", nil)
	req.Host = "api.example.com:443"
	req.Header.Set("X-Forwarded-Host", "hk.example.com, api.example.com")

	require.Equal(t, "hk.example.com", ExtractInboundHost(req, true))
	require.Equal(t, "api.example.com", ExtractInboundHost(req, false))
}

func TestParseRequestStartHeader(t *testing.T) {
	t.Parallel()

	received := time.Unix(1735632000, 500_000_000)

	got := ParseRequestStartHeader("t=1735632000.350", received)
	require.NotNil(t, got)
	require.Equal(t, 150, *got)

	gotMs := ParseRequestStartHeader("1735632000420", received)
	require.NotNil(t, gotMs)
	require.Equal(t, 80, *gotMs)

	// Tiny negative clock skew within 10ms clamps to 0.
	clamped := ParseRequestStartHeader("t=1735632000.505", received)
	require.NotNil(t, clamped)
	require.Equal(t, 0, *clamped)

	// Large skew or future timestamp is rejected.
	require.Nil(t, ParseRequestStartHeader("t=1735632005.000", received))
	require.Nil(t, ParseRequestStartHeader("t=1735631000.000", received))
	require.Nil(t, ParseRequestStartHeader("invalid", received))
}

func TestParseClientRTTHeaders(t *testing.T) {
	t.Parallel()

	ms := ParseClientRTTHeaders("24.6", "99000")
	require.NotNil(t, ms)
	require.Equal(t, 25, *ms)

	us := ParseClientRTTHeaders("", "38400")
	require.NotNil(t, us)
	require.Equal(t, 38, *us)

	require.Nil(t, ParseClientRTTHeaders("-5", ""))
	require.Nil(t, ParseClientRTTHeaders("99999", ""))
	require.Nil(t, ParseClientRTTHeaders("", "not-a-number"))
}

func TestTracerCapturesClientSiteAndUpstreamHTTPTiming(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.ReadAll(r.Body)
		time.Sleep(15 * time.Millisecond)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer srv.Close()

	edgeMs := 32
	rttMs := 18
	ctx, tr := Start(context.Background(), "hk.example.com", time.Now().Add(-5*time.Millisecond), &edgeMs, &rttMs)

	// Simulate reading incoming client body.
	wrappedBody := tr.WrapBody(io.NopCloser(strings.NewReader(`{"model":"gpt-5.4","input":"hello"}`)))
	bodyBytes, err := io.ReadAll(wrappedBody)
	require.NoError(t, err)
	require.NotEmpty(t, bodyBytes)

	// Simulate upstream HTTP call.
	upReq, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+"/v1/responses", strings.NewReader(`{"model":"gpt-5.4"}`))
	require.NoError(t, err)
	upReq, finish := StartUpstreamHTTP(upReq)
	resp, err := srv.Client().Do(upReq)
	finish(resp, err)
	require.NoError(t, err)
	_, err = io.ReadAll(resp.Body)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())

	tr.RecordDownstreamWrite(4*time.Millisecond, 128)

	// CopyContext carries the tracer into async billing workers.
	workerCtx := CopyContext(ctx, context.Background())
	host, summary := Snapshot(workerCtx, time.Now())
	require.Equal(t, "hk.example.com", host)
	require.NotNil(t, summary)
	require.Equal(t, 1, summary.Version)
	require.NotNil(t, summary.EdgeToOriginMs)
	require.Equal(t, 32, *summary.EdgeToOriginMs)
	require.NotNil(t, summary.ClientRTTMs)
	require.Equal(t, 18, *summary.ClientRTTMs)
	require.NotNil(t, summary.ClientBodyReadMs)
	require.NotNil(t, summary.SiteDispatchMs)
	require.NotNil(t, summary.SiteToClientMs)
	require.Equal(t, 4, *summary.SiteToClientMs)
	require.NotNil(t, summary.RequestBytes)
	require.Equal(t, int64(len(bodyBytes)), *summary.RequestBytes)
	require.NotNil(t, summary.ResponseBytes)
	require.Equal(t, int64(128), *summary.ResponseBytes)
	require.Equal(t, "http", summary.UpstreamTransport)
	require.Equal(t, 1, summary.UpstreamAttempts)
	require.NotEmpty(t, summary.UpstreamHost)
	require.NotNil(t, summary.UpstreamTTFBMs)
	require.GreaterOrEqual(t, *summary.UpstreamTTFBMs, 10)
	require.NotNil(t, summary.UpstreamDurationMs)
	require.GreaterOrEqual(t, *summary.UpstreamDurationMs, 10)
}

func TestTracerWSTurnIsolationInheritsHost(t *testing.T) {
	t.Parallel()

	rttMs := 21
	connCtx, _ := Start(context.Background(), "hk.example.com", time.Now(), nil, &rttMs)
	RecordUpstreamWSDial(connCtx, "wss://upstream.example.com/v1/responses", 45*time.Millisecond, true)

	turn2Ctx := StartTurn(connCtx, time.Now())
	ft := 310
	RecordUpstreamWSTurn(turn2Ctx, "upstream.example.com", true, &ft, 1250)

	host, summary := Snapshot(turn2Ctx, time.Now())
	require.Equal(t, "hk.example.com", host)
	require.NotNil(t, summary)
	require.NotNil(t, summary.ClientRTTMs)
	require.Equal(t, 21, *summary.ClientRTTMs)
	require.Equal(t, "upstream.example.com", summary.UpstreamHost)
	require.Equal(t, "websocket", summary.UpstreamTransport)
	require.NotNil(t, summary.UpstreamReused)
	require.True(t, *summary.UpstreamReused)
	require.NotNil(t, summary.UpstreamConnectMs)
	require.Equal(t, 0, *summary.UpstreamConnectMs)
	require.NotNil(t, summary.UpstreamTTFBMs)
	require.Equal(t, 310, *summary.UpstreamTTFBMs)
	require.NotNil(t, summary.UpstreamDurationMs)
	require.Equal(t, 1250, *summary.UpstreamDurationMs)
}
