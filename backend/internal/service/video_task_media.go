package service

import (
	"context"
	"errors"
	"io"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

const VideoTaskMaxMediaBytes int64 = 64 << 20

var errVideoTaskMedia = errors.New("video media unavailable; retry reading later")

type videoTaskReadContextKey struct{}
type videoTaskOwnerRouteKey struct{}
type videoTaskOwnerRoute struct {
	userID, keyID int64
	taskID        string
	groupID       *int64
	platform      string
}

func WithVideoTaskOwnerRoute(ctx context.Context, task *VideoTask) context.Context {
	return context.WithValue(ctx, videoTaskOwnerRouteKey{}, videoTaskOwnerRoute{task.UserID, task.APIKeyID, task.TaskID, task.GroupID, task.Platform})
}

func VideoTaskOwnerRoute(ctx context.Context, key *APIKey) (*int64, string, bool) {
	if ctx == nil || ctx.Value(videoTaskReadContextKey{}) != true {
		return nil, "", false
	}
	route, ok := ctx.Value(videoTaskOwnerRouteKey{}).(videoTaskOwnerRoute)
	if !ok || key == nil || key.ID != route.keyID || key.UserID != route.userID {
		return nil, "", false
	}
	return route.groupID, route.platform, true
}

func WithVideoTaskPanelRead(ctx context.Context) context.Context {
	return WithHTTPUpstreamPublicHostsOnly(WithHTTPUpstreamRedirectsDisabled(context.WithValue(ctx, videoTaskReadContextKey{}, true)))
}

var videoMediaDeniedNetworks = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"), netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"), netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"), netip.MustParsePrefix("2002::/16"),
}

func videoMediaPublicIP(ip net.IP) bool {
	a, ok := netip.AddrFromSlice(ip)
	if !ok {
		return false
	}
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() {
		return false
	}
	if a.Is6() && !netip.MustParsePrefix("2000::/3").Contains(a) {
		return false
	}
	for _, prefix := range videoMediaDeniedNetworks {
		if prefix.Contains(a) {
			return false
		}
	}
	return true
}

func videoMediaURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" ||
		(u.Port() != "" && u.Port() != "443") || len(raw) > 8192 {
		return nil, errVideoTaskMedia
	}
	if ip := net.ParseIP(u.Hostname()); ip != nil && !videoMediaPublicIP(ip) {
		return nil, errVideoTaskMedia
	}
	return u, nil
}

// No proxy, cookies, credentials, redirects or DNS re-resolution at dial time.
// All resolved addresses must be public before dialing a numeric address. TLS
// still verifies the original hostname through net/http's normal transport.
func NewVideoTaskMediaClient() *http.Client {
	t := &http.Transport{TLSHandshakeTimeout: 5 * time.Second, ResponseHeaderTimeout: 10 * time.Second,
		DisableCompression: true, MaxIdleConns: 4, IdleConnTimeout: 30 * time.Second}
	t.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		return videoTaskMediaDial(ctx, network, address, net.DefaultResolver.LookupIPAddr, dialer.DialContext)
	}
	return &http.Client{Transport: t, Timeout: 45 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

func videoTaskMediaDial(ctx context.Context, network, address string,
	lookup func(context.Context, string) ([]net.IPAddr, error), dial func(context.Context, string, string) (net.Conn, error),
) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil || port != "443" {
		return nil, errVideoTaskMedia
	}
	addresses, err := lookup(ctx, host)
	if err != nil || len(addresses) == 0 {
		return nil, errVideoTaskMedia
	}
	for _, a := range addresses {
		if !videoMediaPublicIP(a.IP) {
			return nil, errVideoTaskMedia
		}
	}
	return dial(ctx, network, net.JoinHostPort(addresses[0].IP.String(), port))
}

func ReadVideoTaskMedia(ctx context.Context, client *http.Client, source string) ([]byte, string, error) {
	u, err := videoMediaURL(source)
	if err != nil {
		return nil, "", errVideoTaskMedia
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, "", errVideoTaskMedia
	}
	req.Header.Set("Accept", "video/mp4, video/webm")
	resp, err := client.Do(req)
	if err != nil {
		return nil, "", errVideoTaskMedia
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK || resp.ContentLength > VideoTaskMaxMediaBytes {
		return nil, "", errVideoTaskMedia
	}
	typeName, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if err != nil || (!strings.HasPrefix(typeName, "video/") && typeName != "application/octet-stream") {
		return nil, "", errVideoTaskMedia
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, VideoTaskMaxMediaBytes+1))
	if err != nil || len(body) == 0 || int64(len(body)) > VideoTaskMaxMediaBytes {
		return nil, "", errVideoTaskMedia
	}
	typeName = VideoTaskMediaType(typeName, body)
	if typeName == "" {
		return nil, "", errVideoTaskMedia
	}
	return body, typeName, nil
}

// Some compatible content endpoints return octet-stream. Only recognized
// video container signatures may promote such a body to a video MIME type.
func VideoTaskMediaType(header string, body []byte) string {
	kind, _, err := mime.ParseMediaType(header)
	if err != nil {
		return ""
	}
	if strings.HasPrefix(kind, "video/") {
		return kind
	}
	if kind != "application/octet-stream" {
		return ""
	}
	if len(body) >= 12 && string(body[4:8]) == "ftyp" {
		return "video/mp4"
	}
	if len(body) >= 4 && string(body[:4]) == "\x1a\x45\xdf\xa3" {
		return "video/webm"
	}
	return ""
}

// VideoPanelTaskID comes only from the authenticated history reader.
func VideoPanelTaskID(ctx context.Context, key *APIKey) string {
	if _, _, ok := VideoTaskOwnerRoute(ctx, key); !ok {
		return ""
	}
	route, _ := ctx.Value(videoTaskOwnerRouteKey{}).(videoTaskOwnerRoute)
	return route.taskID
}
