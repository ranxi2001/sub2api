// Package transporttrace captures bounded, request-local network transport
// timings (client <-> site and site <-> upstream) and the normalized client-
// facing inbound host for usage log inspection. It never stores headers,
// bodies, full URLs, query strings, or credentials.
package transporttrace

import (
	"context"
	"crypto/tls"
	"io"
	"math"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxHostLen        = 255
	maxEdgeTransit    = 60 * time.Second
	maxClockSkewGrace = 10 * time.Millisecond
	maxClientRTTMs    = 30_000
	summaryVersion    = 1
)

// Summary is the persisted, admin-facing snapshot of a request's transport
// boundary timings (client <-> site and site <-> upstream).
type Summary struct {
	Version int `json:"version"`

	// Client <-> Site (用户 <-> 站点)
	EdgeToOriginMs   *int   `json:"edge_to_origin_ms,omitempty"`
	ClientRTTMs      *int   `json:"client_rtt_ms,omitempty"`
	ClientBodyReadMs *int   `json:"client_body_read_ms,omitempty"`
	SiteDispatchMs   *int   `json:"site_dispatch_ms,omitempty"`
	SiteToClientMs   *int   `json:"site_to_client_ms,omitempty"`
	RequestBytes     *int64 `json:"request_bytes,omitempty"`
	ResponseBytes    *int64 `json:"response_bytes,omitempty"`

	// Site <-> Upstream (站点 <-> 上游)
	UpstreamHost       string `json:"upstream_host,omitempty"`
	UpstreamTransport  string `json:"upstream_transport,omitempty"`
	UpstreamAttempts   int    `json:"upstream_attempts,omitempty"`
	UpstreamReused     *bool  `json:"upstream_reused,omitempty"`
	UpstreamConnectMs  *int   `json:"upstream_connect_ms,omitempty"`
	UpstreamDNSMs      *int   `json:"upstream_dns_ms,omitempty"`
	UpstreamTCPMs      *int   `json:"upstream_tcp_ms,omitempty"`
	UpstreamTLSMs      *int   `json:"upstream_tls_ms,omitempty"`
	UpstreamWriteMs    *int   `json:"upstream_write_ms,omitempty"`
	UpstreamTTFBMs     *int   `json:"upstream_ttfb_ms,omitempty"`
	UpstreamDurationMs *int   `json:"upstream_duration_ms,omitempty"`
}

type contextKey struct{}

type upstreamAttempt struct {
	host           string
	transport      string
	start          time.Time
	end            time.Time
	connStart      time.Time
	connReady      time.Time
	reused         *bool
	dnsStart       time.Time
	dnsEnd         time.Time
	tcpStart       time.Time
	tcpEnd         time.Time
	tlsStart       time.Time
	tlsEnd         time.Time
	headersWritten time.Time
	requestWritten time.Time
	firstByte      time.Time
	headersAt      time.Time
	connectDur     *time.Duration
	ttfbDur        *time.Duration
	totalDur       *time.Duration
}

// Tracer collects bounded per-request transport metrics safely across goroutines.
type Tracer struct {
	mu             sync.Mutex
	inboundHost    string
	startedAt      time.Time
	edgeToOriginMs *int
	clientRTTMs    *int

	bodyReadDur  time.Duration
	bodyReadSeen bool
	requestBytes int64

	downstreamWriteDur  time.Duration
	downstreamWriteSeen bool
	responseBytes       int64

	attempts       int
	firstUpstream  time.Time
	latestUpstream *upstreamAttempt
}

// Start attaches a new Tracer to parent and returns the derived context.
func Start(parent context.Context, inboundHost string, startedAt time.Time, edgeToOriginMs, clientRTTMs *int) (context.Context, *Tracer) {
	if parent == nil {
		parent = context.Background()
	}
	if startedAt.IsZero() {
		startedAt = time.Now()
	}
	tr := &Tracer{
		inboundHost:    NormalizeHost(inboundHost),
		startedAt:      startedAt,
		edgeToOriginMs: cloneIntPtr(edgeToOriginMs),
		clientRTTMs:    cloneIntPtr(clientRTTMs),
	}
	return context.WithValue(parent, contextKey{}, tr), tr
}

// StartTurn derives a fresh per-turn Tracer (e.g. for a WebSocket turn) that
// inherits the connection's inbound host and optional client RTT without
// carrying over prior turns' upstream timings.
func StartTurn(parent context.Context, turnStart time.Time) context.Context {
	if parent == nil {
		parent = context.Background()
	}
	prev := From(parent)
	if prev == nil {
		return parent
	}
	if turnStart.IsZero() {
		turnStart = time.Now()
	}
	prev.mu.Lock()
	host := prev.inboundHost
	rtt := cloneIntPtr(prev.clientRTTMs)
	prev.mu.Unlock()
	tr := &Tracer{
		inboundHost: host,
		startedAt:   turnStart,
		clientRTTMs: rtt,
	}
	return context.WithValue(parent, contextKey{}, tr)
}

// From retrieves the active Tracer from ctx, or nil if absent.
func From(ctx context.Context) *Tracer {
	if ctx == nil {
		return nil
	}
	tr, _ := ctx.Value(contextKey{}).(*Tracer)
	return tr
}

// CopyContext copies the active Tracer from parent into base (used by detached
// async billing workers).
func CopyContext(parent, base context.Context) context.Context {
	if base == nil {
		base = context.Background()
	}
	if tr := From(parent); tr != nil {
		return context.WithValue(base, contextKey{}, tr)
	}
	return base
}

// InboundHost returns the sanitized client-facing site host stored in ctx.
func InboundHost(ctx context.Context) string {
	tr := From(ctx)
	if tr == nil {
		return ""
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return tr.inboundHost
}

// WrapBody wraps an incoming request body to measure client -> site upload
// read time and total request payload bytes.
func (tr *Tracer) WrapBody(body io.ReadCloser) io.ReadCloser {
	if tr == nil || body == nil {
		return body
	}
	return &tracedBody{ReadCloser: body, tr: tr}
}

type tracedBody struct {
	io.ReadCloser
	tr *Tracer
}

func (b *tracedBody) Read(p []byte) (int, error) {
	start := time.Now()
	n, err := b.ReadCloser.Read(p)
	elapsed := time.Since(start)
	b.tr.mu.Lock()
	b.tr.bodyReadSeen = true
	b.tr.bodyReadDur += elapsed
	if n > 0 {
		b.tr.requestBytes += int64(n)
	}
	b.tr.mu.Unlock()
	return n, err
}

// RecordDownstreamWrite accumulates time and bytes spent writing or flushing
// response data back to the client.
func (tr *Tracer) RecordDownstreamWrite(elapsed time.Duration, bytes int64) {
	if tr == nil {
		return
	}
	tr.mu.Lock()
	tr.downstreamWriteSeen = true
	if elapsed > 0 {
		tr.downstreamWriteDur += elapsed
	}
	if bytes > 0 {
		tr.responseBytes += bytes
	}
	tr.mu.Unlock()
}

// StartUpstreamHTTP attaches an httptrace.ClientTrace to req and tracks the
// upstream HTTP attempt's DNS/TCP/TLS connect, request write, TTFB, and total
// upstream transfer duration (until resp.Body EOF or Close).
func StartUpstreamHTTP(req *http.Request) (*http.Request, func(*http.Response, error)) {
	if req == nil {
		return req, func(*http.Response, error) {}
	}
	tr := From(req.Context())
	if tr == nil {
		return req, func(*http.Response, error) {}
	}

	now := time.Now()
	host := ""
	if req.URL != nil {
		host = NormalizeHost(req.URL.Host)
	}
	attempt := &upstreamAttempt{
		host:      host,
		transport: "http",
		start:     now,
	}

	tr.mu.Lock()
	tr.attempts++
	if tr.firstUpstream.IsZero() {
		tr.firstUpstream = now
	}
	tr.latestUpstream = attempt
	tr.mu.Unlock()

	trace := &httptrace.ClientTrace{
		GetConn: func(string) {
			tr.mu.Lock()
			if attempt.connStart.IsZero() {
				attempt.connStart = time.Now()
			}
			tr.mu.Unlock()
		},
		GotConn: func(info httptrace.GotConnInfo) {
			t := time.Now()
			reused := info.Reused
			tr.mu.Lock()
			attempt.reused = &reused
			attempt.connReady = t
			tr.mu.Unlock()
		},
		DNSStart: func(httptrace.DNSStartInfo) {
			tr.mu.Lock()
			attempt.dnsStart = time.Now()
			tr.mu.Unlock()
		},
		DNSDone: func(httptrace.DNSDoneInfo) {
			tr.mu.Lock()
			attempt.dnsEnd = time.Now()
			tr.mu.Unlock()
		},
		ConnectStart: func(string, string) {
			tr.mu.Lock()
			if attempt.tcpStart.IsZero() {
				attempt.tcpStart = time.Now()
			}
			tr.mu.Unlock()
		},
		ConnectDone: func(string, string, error) {
			tr.mu.Lock()
			attempt.tcpEnd = time.Now()
			tr.mu.Unlock()
		},
		TLSHandshakeStart: func() {
			tr.mu.Lock()
			attempt.tlsStart = time.Now()
			tr.mu.Unlock()
		},
		TLSHandshakeDone: func(tls.ConnectionState, error) {
			tr.mu.Lock()
			attempt.tlsEnd = time.Now()
			tr.mu.Unlock()
		},
		WroteHeaders: func() {
			tr.mu.Lock()
			attempt.headersWritten = time.Now()
			tr.mu.Unlock()
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err != nil {
				return
			}
			tr.mu.Lock()
			attempt.requestWritten = time.Now()
			tr.mu.Unlock()
		},
		GotFirstResponseByte: func() {
			tr.mu.Lock()
			if attempt.firstByte.IsZero() {
				attempt.firstByte = time.Now()
			}
			tr.mu.Unlock()
		},
	}

	tracedReq := req.WithContext(httptrace.WithClientTrace(req.Context(), trace))

	finish := func(resp *http.Response, err error) {
		now := time.Now()
		tr.mu.Lock()
		if resp != nil && attempt.headersAt.IsZero() {
			attempt.headersAt = now
		}
		if err != nil || resp == nil || resp.Body == nil {
			if attempt.end.IsZero() {
				attempt.end = now
			}
		}
		tr.mu.Unlock()
		if err == nil && resp != nil && resp.Body != nil {
			resp.Body = &upstreamResponseBody{
				ReadCloser: resp.Body,
				tr:         tr,
				attempt:    attempt,
			}
		}
	}
	return tracedReq, finish
}

type upstreamResponseBody struct {
	io.ReadCloser
	tr      *Tracer
	attempt *upstreamAttempt
	once    sync.Once
}

func (b *upstreamResponseBody) markEnd() {
	b.once.Do(func() {
		now := time.Now()
		b.tr.mu.Lock()
		if b.attempt.end.IsZero() {
			b.attempt.end = now
		}
		b.tr.mu.Unlock()
	})
}

func (b *upstreamResponseBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.markEnd()
	}
	return n, err
}

func (b *upstreamResponseBody) Close() error {
	err := b.ReadCloser.Close()
	b.markEnd()
	return err
}

// RecordUpstreamWSDial records a WebSocket upstream dial attempt's host and
// handshake duration.
func RecordUpstreamWSDial(ctx context.Context, wsURL string, dialDuration time.Duration, connected bool) {
	tr := From(ctx)
	if tr == nil {
		return
	}
	host := ""
	if parsed, err := url.Parse(strings.TrimSpace(wsURL)); err == nil && parsed != nil {
		host = NormalizeHost(parsed.Host)
	}
	now := time.Now()
	start := now.Add(-dialDuration)
	if dialDuration < 0 {
		dialDuration = 0
		start = now
	}
	reused := false
	dur := dialDuration
	attempt := &upstreamAttempt{
		host:       host,
		transport:  "websocket",
		start:      start,
		reused:     &reused,
		connectDur: &dur,
	}
	if !connected {
		attempt.end = now
	}
	tr.mu.Lock()
	tr.attempts++
	if tr.firstUpstream.IsZero() {
		tr.firstUpstream = start
	}
	tr.latestUpstream = attempt
	tr.mu.Unlock()
}

// RecordUpstreamWSTurn fills in WebSocket turn timing when a turn runs over an
// existing (or freshly dialed) WebSocket connection.
func RecordUpstreamWSTurn(ctx context.Context, upstreamHost string, reused bool, firstTokenMs *int, durationMs int) {
	tr := From(ctx)
	if tr == nil {
		return
	}
	host := NormalizeHost(upstreamHost)
	dur := time.Duration(maxInt(durationMs, 0)) * time.Millisecond
	var ttfb *time.Duration
	if firstTokenMs != nil && *firstTokenMs >= 0 {
		d := time.Duration(*firstTokenMs) * time.Millisecond
		ttfb = &d
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if tr.latestUpstream == nil || tr.latestUpstream.transport != "websocket" {
		r := reused
		a := &upstreamAttempt{
			host:      host,
			transport: "websocket",
			start:     tr.startedAt,
			reused:    &r,
			ttfbDur:   ttfb,
			totalDur:  &dur,
		}
		if reused {
			zero := time.Duration(0)
			a.connectDur = &zero
		}
		tr.attempts++
		if tr.firstUpstream.IsZero() {
			tr.firstUpstream = tr.startedAt
		}
		tr.latestUpstream = a
		return
	}
	if tr.latestUpstream.host == "" && host != "" {
		tr.latestUpstream.host = host
	}
	if ttfb != nil && tr.latestUpstream.ttfbDur == nil {
		tr.latestUpstream.ttfbDur = ttfb
	}
	tr.latestUpstream.totalDur = &dur
}

// Snapshot freezes the current measurements into an inbound host string and a
// bounded Summary suitable for JSONB persistence. Returns nil Summary if no
// transport observation was recorded in ctx.
func Snapshot(ctx context.Context, now time.Time) (string, *Summary) {
	tr := From(ctx)
	if tr == nil {
		return "", nil
	}
	if now.IsZero() {
		now = time.Now()
	}

	tr.mu.Lock()
	defer tr.mu.Unlock()

	s := &Summary{
		Version:        summaryVersion,
		EdgeToOriginMs: cloneIntPtr(tr.edgeToOriginMs),
		ClientRTTMs:    cloneIntPtr(tr.clientRTTMs),
	}

	hasData := s.EdgeToOriginMs != nil || s.ClientRTTMs != nil
	if tr.bodyReadSeen {
		v := durationMs(tr.bodyReadDur)
		s.ClientBodyReadMs = &v
		hasData = true
	}
	if tr.requestBytes > 0 {
		v := tr.requestBytes
		s.RequestBytes = &v
		hasData = true
	}
	if tr.downstreamWriteSeen {
		v := durationMs(tr.downstreamWriteDur)
		s.SiteToClientMs = &v
		hasData = true
	}
	if tr.responseBytes > 0 {
		v := tr.responseBytes
		s.ResponseBytes = &v
		hasData = true
	}

	if !tr.startedAt.IsZero() && !tr.firstUpstream.IsZero() && !tr.firstUpstream.Before(tr.startedAt) {
		preUpstream := tr.firstUpstream.Sub(tr.startedAt)
		dispatch := preUpstream
		if tr.bodyReadSeen && tr.bodyReadDur > 0 {
			dispatch -= tr.bodyReadDur
			if dispatch < 0 {
				dispatch = 0
			}
		}
		v := durationMs(dispatch)
		s.SiteDispatchMs = &v
		hasData = true
	}

	if tr.latestUpstream != nil {
		a := tr.latestUpstream
		s.UpstreamHost = a.host
		s.UpstreamTransport = a.transport
		s.UpstreamAttempts = tr.attempts
		if a.reused != nil {
			r := *a.reused
			s.UpstreamReused = &r
		}
		if a.connectDur != nil {
			v := durationMs(*a.connectDur)
			s.UpstreamConnectMs = &v
		} else if a.reused != nil && *a.reused {
			v := 0
			s.UpstreamConnectMs = &v
		} else if !a.connStart.IsZero() && !a.connReady.IsZero() && !a.connReady.Before(a.connStart) {
			v := durationMs(a.connReady.Sub(a.connStart))
			s.UpstreamConnectMs = &v
		}
		if !a.dnsStart.IsZero() && !a.dnsEnd.IsZero() && !a.dnsEnd.Before(a.dnsStart) {
			v := durationMs(a.dnsEnd.Sub(a.dnsStart))
			s.UpstreamDNSMs = &v
		}
		if !a.tcpStart.IsZero() && !a.tcpEnd.IsZero() && !a.tcpEnd.Before(a.tcpStart) {
			v := durationMs(a.tcpEnd.Sub(a.tcpStart))
			s.UpstreamTCPMs = &v
		}
		if !a.tlsStart.IsZero() && !a.tlsEnd.IsZero() && !a.tlsEnd.Before(a.tlsStart) {
			v := durationMs(a.tlsEnd.Sub(a.tlsStart))
			s.UpstreamTLSMs = &v
		}
		if !a.headersWritten.IsZero() && !a.requestWritten.IsZero() && !a.requestWritten.Before(a.headersWritten) {
			v := durationMs(a.requestWritten.Sub(a.headersWritten))
			s.UpstreamWriteMs = &v
		}
		if a.ttfbDur != nil {
			v := durationMs(*a.ttfbDur)
			s.UpstreamTTFBMs = &v
		} else if !a.firstByte.IsZero() {
			base := a.requestWritten
			if base.IsZero() {
				base = a.connReady
			}
			if base.IsZero() {
				base = a.start
			}
			if !base.IsZero() && !a.firstByte.Before(base) {
				v := durationMs(a.firstByte.Sub(base))
				s.UpstreamTTFBMs = &v
			}
		} else if !a.headersAt.IsZero() && !a.start.IsZero() && !a.headersAt.Before(a.start) {
			v := durationMs(a.headersAt.Sub(a.start))
			s.UpstreamTTFBMs = &v
		}

		if a.totalDur != nil {
			v := durationMs(*a.totalDur)
			s.UpstreamDurationMs = &v
		} else if !a.start.IsZero() {
			end := a.end
			if end.IsZero() {
				end = now
			}
			if !end.Before(a.start) {
				v := durationMs(end.Sub(a.start))
				s.UpstreamDurationMs = &v
			}
		}
		hasData = true
	}

	if !hasData {
		return tr.inboundHost, nil
	}
	return tr.inboundHost, s
}

// ExtractInboundHost returns the normalized client-facing host for a request.
// When trustForwarded is true, X-Forwarded-Host takes precedence over Host.
func ExtractInboundHost(req *http.Request, trustForwarded bool) string {
	if req == nil {
		return ""
	}
	if trustForwarded {
		if host := NormalizeHost(req.Header.Get("X-Forwarded-Host")); host != "" {
			return host
		}
	}
	return NormalizeHost(req.Host)
}

// NormalizeHost sanitizes a Host / X-Forwarded-Host value into a lowercase,
// bounded RFC hostname (or IP) with default ports (:80 / :443) stripped.
// Returns "" for empty or malformed values.
func NormalizeHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if idx := strings.IndexByte(raw, ','); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	if raw == "" || len(raw) > maxHostLen {
		return ""
	}
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c <= 0x20 || c >= 0x7f || c == '/' || c == '\\' || c == '?' || c == '#' || c == '@' || c == ';' || c == '"' || c == '\'' {
			return ""
		}
	}

	host := strings.ToLower(raw)
	port := ""
	if h, p, err := net.SplitHostPort(host); err == nil {
		if !isValidPort(p) {
			return ""
		}
		host = h
		if p != "80" && p != "443" {
			port = p
		}
	} else if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	} else if strings.Count(host, ":") > 1 {
		// Bare IPv6 literal without brackets
		if net.ParseIP(host) == nil {
			return ""
		}
	} else if strings.Contains(host, ":") {
		// Invalid host:port
		return ""
	}

	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
		if port != "" {
			res := net.JoinHostPort(host, port)
			if len(res) > maxHostLen {
				return ""
			}
			return res
		}
		return host
	}

	if !isValidHostname(host) {
		return ""
	}
	if port != "" {
		res := host + ":" + port
		if len(res) > maxHostLen {
			return ""
		}
		return res
	}
	return host
}

func isValidPort(port string) bool {
	if port == "" || len(port) > 5 {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

func isValidHostname(host string) bool {
	if len(host) == 0 || len(host) > maxHostLen {
		return false
	}
	labels := strings.Split(host, ".")
	for _, label := range labels {
		if len(label) == 0 || len(label) > 63 {
			return false
		}
		if label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

// ParseRequestStartHeader parses standard reverse-proxy request-start timestamp
// headers (e.g. Nginx/Caddy/HAProxy `X-Request-Start: t=1735632000.123` or
// Unix epoch seconds/ms) and returns edge-to-origin transit latency in ms.
func ParseRequestStartHeader(raw string, receivedAt time.Time) *int {
	raw = strings.TrimSpace(raw)
	if raw == "" || receivedAt.IsZero() {
		return nil
	}
	if idx := strings.IndexByte(raw, ','); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	raw = strings.TrimPrefix(raw, "t=")
	raw = strings.TrimPrefix(raw, "T=")
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	val, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(val) || math.IsInf(val, 0) || val <= 0 {
		return nil
	}

	var start time.Time
	switch {
	case val >= 1e14 && val < 1e17:
		// Epoch microseconds
		sec := int64(val / 1e6)
		nsec := int64(math.Round(math.Mod(val, 1e6) * 1e3))
		start = time.Unix(sec, nsec)
	case val >= 1e11 && val < 1e14:
		// Epoch milliseconds
		sec := int64(val / 1e3)
		nsec := int64(math.Round(math.Mod(val, 1e3) * 1e6))
		start = time.Unix(sec, nsec)
	case val >= 1e9 && val < 1e11:
		// Epoch seconds (integer or fractional)
		sec, frac := math.Modf(val)
		start = time.Unix(int64(sec), int64(math.Round(frac*1e9)))
	default:
		return nil
	}

	delta := receivedAt.Sub(start)
	if delta < -maxClockSkewGrace || delta > maxEdgeTransit {
		return nil
	}
	if delta < 0 {
		delta = 0
	}
	ms := durationMs(delta)
	return &ms
}

// ParseClientRTTHeaders parses optional proxy-injected client TCP RTT headers.
// X-Client-RTT-Ms is interpreted in milliseconds; X-Client-RTT-Us (such as
// Nginx's $tcpinfo_rtt) is interpreted in microseconds.
func ParseClientRTTHeaders(rttMsRaw, rttUsRaw string) *int {
	if raw := firstCommaItem(rttMsRaw); raw != "" {
		if val, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) && val >= 0 && val <= maxClientRTTMs {
			ms := int(math.Round(val))
			return &ms
		}
	}
	if raw := firstCommaItem(rttUsRaw); raw != "" {
		if val, err := strconv.ParseFloat(raw, 64); err == nil && !math.IsNaN(val) && !math.IsInf(val, 0) && val >= 0 && val <= maxClientRTTMs*1000 {
			ms := int(math.Round(val / 1000.0))
			return &ms
		}
	}
	return nil
}

func firstCommaItem(raw string) string {
	raw = strings.TrimSpace(raw)
	if idx := strings.IndexByte(raw, ','); idx >= 0 {
		raw = strings.TrimSpace(raw[:idx])
	}
	return raw
}

func durationMs(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int(math.Round(float64(d) / float64(time.Millisecond)))
}

func cloneIntPtr(v *int) *int {
	if v == nil {
		return nil
	}
	c := *v
	return &c
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
