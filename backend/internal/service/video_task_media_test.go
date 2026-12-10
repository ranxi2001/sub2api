package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestVideoTaskMediaBlocksPrivateAddressesAndUnsafeURLs(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.64.0.1", "::1", "fc00::1", "::ffff:192.168.1.1", "0.0.0.0", "198.18.0.1", "2001:db8::1"} {
		require.False(t, videoMediaPublicIP(net.ParseIP(address)), address)
	}
	for _, raw := range []string{"http://media.example/a", "https://user:secret@media.example/a", "https://media.example:8443/a", "file:///tmp/a", "https://127.0.0.1/a", "https://media.example/a#fragment"} {
		_, err := videoMediaURL(raw)
		require.Error(t, err, raw)
	}
}

func TestVideoTaskMediaPinsPublicDNSAndRejectsMixedAnswers(t *testing.T) {
	dialed := ""
	dial := func(_ context.Context, _, address string) (net.Conn, error) {
		dialed = address
		return nil, errors.New("fixture connection")
	}
	lookup := func(_ context.Context, host string) ([]net.IPAddr, error) {
		require.Equal(t, "media.example", host)
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}}, nil
	}
	_, _ = videoTaskMediaDial(context.Background(), "tcp", "media.example:443", lookup, dial)
	require.Equal(t, "8.8.8.8:443", dialed, "dial must not re-resolve the untrusted hostname")
	dialed = ""
	lookup = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("8.8.8.8")}, {IP: net.ParseIP("127.0.0.1")}}, nil
	}
	_, err := videoTaskMediaDial(context.Background(), "tcp", "media.example:443", lookup, dial)
	require.Error(t, err)
	require.Empty(t, dialed)
}

func TestVideoTaskPanelReadKeepsCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	upstream, release := detachUpstreamContext(WithVideoTaskPanelRead(ctx))
	defer release()
	cancel()
	require.ErrorIs(t, upstream.Err(), context.Canceled)
	require.True(t, HTTPUpstreamPublicHostsOnly(upstream))
	require.True(t, HTTPUpstreamRedirectsDisabled(upstream))
}

func TestVideoTaskOwnerRouteCannotCrossUserOrKey(t *testing.T) {
	group := int64(9)
	ctx := WithVideoTaskOwnerRoute(WithVideoTaskPanelRead(context.Background()), &VideoTask{UserID: 1, APIKeyID: 2, GroupID: &group, Platform: PlatformQwen})
	for _, key := range []*APIKey{{ID: 2, UserID: 3}, {ID: 4, UserID: 1}, nil} {
		_, _, ok := VideoTaskOwnerRoute(ctx, key)
		require.False(t, ok)
	}
	id, platform, ok := VideoTaskOwnerRoute(ctx, &APIKey{ID: 2, UserID: 1})
	require.True(t, ok)
	require.Equal(t, int64(9), *id)
	require.Equal(t, PlatformQwen, platform)
}

func TestVideoTaskOctetStreamRequiresVideoContainer(t *testing.T) {
	require.Equal(t, "video/mp4", VideoTaskMediaType("application/octet-stream", []byte("\x00\x00\x00\x18ftypisom")))
	require.Equal(t, "video/webm", VideoTaskMediaType("application/octet-stream", []byte("\x1a\x45\xdf\xa3fixture")))
	require.Empty(t, VideoTaskMediaType("application/octet-stream", []byte("<html>private error</html>")))
	require.Empty(t, VideoTaskMediaType("text/html", []byte("\x00\x00\x00\x18ftypisom")))
}

type videoMediaRoundTrip func(*http.Request) (*http.Response, error)

func (f videoMediaRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestVideoTaskMediaRejectsRedirectsTypesAndSizeWithoutCredentials(t *testing.T) {
	for _, tc := range []struct {
		status int
		kind   string
		size   int64
	}{
		{302, "video/mp4", 5}, {200, "text/html", 5}, {200, "video/mp4", VideoTaskMaxMediaBytes + 1},
	} {
		client := NewVideoTaskMediaClient()
		client.Transport = videoMediaRoundTrip(func(req *http.Request) (*http.Response, error) {
			require.Empty(t, req.Header.Get("Authorization"))
			require.Empty(t, req.Header.Get("Cookie"))
			return &http.Response{StatusCode: tc.status, Header: http.Header{"Content-Type": {tc.kind}, "Location": {"https://private.example/token"}}, ContentLength: tc.size, Body: io.NopCloser(strings.NewReader("video")), Request: req}, nil
		})
		_, _, err := ReadVideoTaskMedia(context.Background(), client, "https://media.example/a.mp4?sig=secret")
		require.Error(t, err)
		require.NotContains(t, err.Error(), "secret")
	}
}
