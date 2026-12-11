package repository

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/requesttiming"
	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type http2FeedbackRead struct {
	data string
	err  error
}

type http2FeedbackBody struct {
	reads []http2FeedbackRead
	index int
}

func (b *http2FeedbackBody) Read(p []byte) (int, error) {
	if b.index >= len(b.reads) {
		if len(b.reads) > 0 && b.reads[len(b.reads)-1].err != nil {
			return 0, b.reads[len(b.reads)-1].err
		}
		return 0, io.EOF
	}
	step := b.reads[b.index]
	b.index++
	return copy(p, step.data), step.err
}

func (*http2FeedbackBody) Close() error { return nil }

func newHTTP2FeedbackService(t *testing.T, proxy string, regional bool) (*httpUpstreamService, *upstreamClientEntry) {
	t.Helper()
	cfg := &config.Config{
		Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{AllowPrivateHosts: true}},
		Gateway: config.GatewayConfig{OpenAIHTTP2: config.GatewayOpenAIHTTP2Config{
		Enabled: true, AllowProxyFallbackToHTTP1: true,
		FallbackErrorThreshold: 3, FallbackWindowSeconds: 60, FallbackTTLSeconds: 600,
		}},
	}
	if regional {
		routingCfg := regionalHTTPConfig(t, proxy, "api.openai.test")
		routingCfg.Security = cfg.Security
		routingCfg.Gateway.OpenAIHTTP2 = cfg.Gateway.OpenAIHTTP2
		cfg = routingCfg
	}
	svc, ok := NewHTTPUpstream(cfg).(*httpUpstreamService)
	require.True(t, ok)
	entry, err := svc.getClientEntry(proxy, 41, 2, service.HTTPUpstreamProfileOpenAI, false, true)
	require.NoError(t, err)
	require.Equal(t, upstreamProtocolModeOpenAIH2, entry.protocolMode)
	return svc, entry
}

func installHTTP2FeedbackBodies(entry *upstreamClientEntry, bodies ...io.ReadCloser) {
	responses := make([]*http.Response, len(bodies))
	for i, body := range bodies {
		responses[i] = &http.Response{
			StatusCode: http.StatusOK, Header: make(http.Header), Body: body, ContentLength: -1,
		}
	}
	installHTTP2FeedbackResponses(entry, responses...)
}

func installHTTP2FeedbackResponses(entry *upstreamClientEntry, responses ...*http.Response) {
	index := 0
	entry.client = &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		resp := responses[index]
		index++
		// Custom transports may omit Request. Feedback must use the caller's
		// request state, and inspect the body and length as returned here.
		return resp, nil
	})}
}

func http2FeedbackRequest(t *testing.T, ctx context.Context) *http.Request {
	t.Helper()
	ctx = service.WithHTTPUpstreamProfile(ctx, service.HTTPUpstreamProfileOpenAI)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.test/v1/responses", strings.NewReader(`{"stream":true}`))
	require.NoError(t, err)
	return req
}

func http2FeedbackTimingRequest(t *testing.T, ctx context.Context) *http.Request {
	t.Helper()
	collector := requesttiming.New(time.Now(), -1)
	req := http2FeedbackRequest(t, requesttiming.With(ctx, collector))
	req, trace := requesttiming.StartAttempt(req, 41, 0)
	require.NotNil(t, trace, "activate both stage and transport response timing wrappers")
	return req
}

func openHTTP2FeedbackResponse(t *testing.T, send func() (*http.Response, error)) *http.Response {
	t.Helper()
	resp, err := send()
	require.NoError(t, err)
	require.NotNil(t, resp)
	return resp
}

func TestOpenAIHTTP2BodyErrorsReachConfiguredThresholdAcrossDoResponses(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, entry := newHTTP2FeedbackService(t, proxy, false)
	protocolErr := errors.New("http2: protocol error")
	installHTTP2FeedbackResponses(entry,
		&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
			Body: &http2FeedbackBody{reads: []http2FeedbackRead{{data: "partial"}, {err: protocolErr}}}},
		&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
			Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}}},
		&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
			Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}}},
	)
	first := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	if _, ok := first.Body.(*openAIHTTP2FeedbackBody); !ok {
		t.Fatalf("unexpected response body wrapper type %T", first.Body)
	}
	require.Zero(t, first.ContentLength)
	firstBody, firstErr := io.ReadAll(first.Body)
	require.Equal(t, "partial", string(firstBody))
	require.ErrorIs(t, firstErr, protocolErr)
	_, repeatedErr := first.Body.Read(make([]byte, 1))
	require.ErrorIs(t, repeatedErr, protocolErr)
	require.NoError(t, first.Body.Close())
	require.NoError(t, first.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "one request must contribute one body error despite repeated reads and Close")
	require.Zero(t, entry.inFlight, "response Close must release its in-flight entry exactly once")

	second := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err := io.ReadAll(second.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, second.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "ContentLength zero must not hide the actual body error")
	third := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err = io.ReadAll(third.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, third.Body.Close())
	require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy), "successfully received headers must not clear prior body errors")
}

func TestOpenAIHTTP2OnlyCompleteEOFResetsBodyErrorWindow(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, entry := newHTTP2FeedbackService(t, proxy, false)
	protocolErr := errors.New("http2: protocol error")
	installHTTP2FeedbackBodies(entry,
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{data: "complete", err: io.EOF}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
	)
	request := func() *http.Response {
		return openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
			return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
		})
	}
	readAndClose := func(resp *http.Response, want error) {
		t.Helper()
		_, err := io.ReadAll(resp.Body)
		if want == nil {
			require.NoError(t, err)
		} else {
			require.ErrorIs(t, err, want)
		}
		require.NoError(t, resp.Body.Close())
	}

	readAndClose(request(), protocolErr)
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy))
	readAndClose(request(), nil)
	readAndClose(request(), protocolErr)
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "a fully read EOF response must reset the error window")
	readAndClose(request(), protocolErr)
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy))
	readAndClose(request(), protocolErr)
	require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy))
}

func TestOpenAIHTTP2UnreadCloseAndCancellationDoNotResetOrCountBodyErrors(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, entry := newHTTP2FeedbackService(t, proxy, false)
	protocolErr := errors.New("http2: protocol error")
	installHTTP2FeedbackBodies(entry,
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{data: "unread"}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: io.EOF}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
	)
	request := func(ctx context.Context) *http.Response {
		return openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
			return svc.Do(http2FeedbackRequest(t, ctx), proxy, 41, 2)
		})
	}
	first := request(t.Context())
	_, err := io.ReadAll(first.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, first.Body.Close())

	unread := request(t.Context())
	buf := make([]byte, 16)
	n, readErr := unread.Body.Read(buf)
	require.NoError(t, readErr)
	require.Equal(t, "unread", string(buf[:n]))
	require.NoError(t, unread.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "closing a partially read body must not reset the failure window")

	canceledCtx, cancel := context.WithCancel(t.Context())
	canceled := request(canceledCtx)
	cancel()
	_, err = canceled.Body.Read(make([]byte, 1))
	require.ErrorIs(t, err, io.EOF)
	require.NoError(t, canceled.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "EOF after request cancellation must not reset the failure window")

	last := request(t.Context())
	_, err = io.ReadAll(last.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, last.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "early close and cancellation must not add or reset errors")
	next := request(t.Context())
	_, err = io.ReadAll(next.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, next.Body.Close())
	require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy))
}

func TestOpenAIHTTP2RegionalRoundTripUsesBodyThresholdAcrossResponses(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, entry := newHTTP2FeedbackService(t, proxy, true)
	protocolErr := errors.New("http2: stream error")
	installHTTP2FeedbackBodies(entry,
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
	)
	for i := 0; i < 3; i++ {
		resp := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
			return svc.Do(http2FeedbackRequest(t, t.Context()), "", 41, 2)
		})
		_, err := io.ReadAll(resp.Body)
		require.ErrorIs(t, err, protocolErr)
		require.NoError(t, resp.Body.Close())
		require.Equal(t, i == 2, svc.isOpenAIHTTP2FallbackActive(proxy), "regional headers must not clear body error history")
	}
}

func TestOpenAIHTTP2ClientConnectionLostStillFallsBackOnFirstBodyError(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, entry := newHTTP2FeedbackService(t, proxy, false)
	installHTTP2FeedbackBodies(entry, &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: client connection lost")}}})
	resp := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err := io.ReadAll(resp.Body)
	require.ErrorContains(t, err, "http2: client connection lost")
	require.NoError(t, resp.Body.Close())
	require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy), "the explicit lost-connection rule remains immediate")
}

func TestOpenAIHTTP2TLSFingerprintPathDoesNotChangeHTTP2BodyErrorWindow(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	svc, h2Entry := newHTTP2FeedbackService(t, proxy, false)
	protocolErr := errors.New("http2: protocol error")
	installHTTP2FeedbackBodies(h2Entry,
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
		&http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}},
	)
	seed := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err := io.ReadAll(seed.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, seed.Body.Close())
	secondSeed := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err = io.ReadAll(secondSeed.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, secondSeed.Body.Close())

	fingerprint := &tlsfingerprint.Profile{Name: "http2-body-feedback-test"}
	tlsEntry, err := svc.getClientEntryWithTLS(proxy, 41, 2, fingerprint, service.HTTPUpstreamProfileOpenAI, false, true)
	require.NoError(t, err)
	require.NotEqual(t, upstreamProtocolModeOpenAIH2, tlsEntry.protocolMode, "TLS fingerprint transport keeps its existing protocol boundary")
	installHTTP2FeedbackBodies(tlsEntry, &http2FeedbackBody{reads: []http2FeedbackRead{{err: protocolErr}}})
	tlsResp := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.DoWithTLS(http2FeedbackRequest(t, t.Context()), proxy, 41, 2, fingerprint)
	})
	_, err = io.ReadAll(tlsResp.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, tlsResp.Body.Close())
	require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "the non-H2 TLS transport must not alter HTTP/2 feedback state")

	next := openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
		return svc.Do(http2FeedbackRequest(t, t.Context()), proxy, 41, 2)
	})
	_, err = io.ReadAll(next.Body)
	require.ErrorIs(t, err, protocolErr)
	require.NoError(t, next.Body.Close())
	require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy), "the next H2 failure must still reach the original threshold")
}

func TestOpenAIHTTP2FeedbackRequiresEnabledOpenAIProxyH2(t *testing.T) {
	for _, tc := range []struct {
		name    string
		enabled bool
		profile service.HTTPUpstreamProfile
		proxy   string
	}{
		{name: "disabled", enabled: false, profile: service.HTTPUpstreamProfileOpenAI, proxy: "http://proxy.local:8080"},
		{name: "other profile", enabled: true, profile: service.HTTPUpstreamProfileDefault, proxy: "http://proxy.local:8080"},
		{name: "direct", enabled: true, profile: service.HTTPUpstreamProfileOpenAI, proxy: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{
				Security: config.SecurityConfig{URLAllowlist: config.URLAllowlistConfig{AllowPrivateHosts: true}},
				Gateway: config.GatewayConfig{OpenAIHTTP2: config.GatewayOpenAIHTTP2Config{
					Enabled: tc.enabled, AllowProxyFallbackToHTTP1: true, FallbackErrorThreshold: 2,
				}},
			}
			svc := NewHTTPUpstream(cfg).(*httpUpstreamService)
			entry, err := svc.getClientEntry(tc.proxy, 41, 2, tc.profile, false, true)
			require.NoError(t, err)
			installHTTP2FeedbackBodies(entry, &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: protocol error")}}})
			ctx := service.WithHTTPUpstreamProfile(t.Context(), tc.profile)
			req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://api.openai.test/v1/responses", nil)
			require.NoError(t, err)
			resp, err := svc.Do(req, tc.proxy, 41, 2)
			require.NoError(t, err)
			_, err = io.ReadAll(resp.Body)
			require.ErrorContains(t, err, "http2: protocol error")
			require.NoError(t, resp.Body.Close())
			require.False(t, svc.isOpenAIHTTP2FallbackActive(tc.proxy))
		})
	}
}

func TestOpenAIHTTP2EmptyBodyResponsesResetOnlyWhenComplete(t *testing.T) {
	const proxy = "http://proxy.local:8080"
	for _, path := range []struct {
		name     string
		regional bool
		timing   bool
	}{
		{name: "ordinary"},
		{name: "ordinary with timing", timing: true},
		{name: "regional", regional: true},
		{name: "regional with timing", regional: true, timing: true},
	} {
		for _, body := range []struct {
			name string
			body io.ReadCloser
		}{
			{name: "NoBody", body: http.NoBody},
			{name: "nil"},
		} {
			t.Run(path.name+"/"+body.name, func(t *testing.T) {
				svc, entry := newHTTP2FeedbackService(t, proxy, path.regional)
				installHTTP2FeedbackResponses(entry,
					&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
						Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: protocol error")}}}},
					&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0, Body: body.body},
					&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
						Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: protocol error")}}}},
					&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
						Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: protocol error")}}}},
					&http.Response{StatusCode: http.StatusOK, Header: make(http.Header), ContentLength: 0,
						Body: &http2FeedbackBody{reads: []http2FeedbackRead{{err: errors.New("http2: protocol error")}}}},
				)
				requestProxy := proxy
				if path.regional {
					requestProxy = ""
				}
				send := func() *http.Response {
					return openHTTP2FeedbackResponse(t, func() (*http.Response, error) {
						var req *http.Request
						if path.timing {
							req = http2FeedbackTimingRequest(t, t.Context())
						} else {
							req = http2FeedbackRequest(t, t.Context())
						}
						return svc.Do(req, requestProxy, 41, 2)
					})
				}
				seed := send()
				_, err := io.ReadAll(seed.Body)
				require.ErrorContains(t, err, "http2: protocol error")
				require.NoError(t, seed.Body.Close())
				require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy))
				resp := send()
				require.NotNil(t, resp.Body)
				// A real empty body is already complete; Close alone must reset
				// the window even when timing hides its original identity.
				require.NoError(t, resp.Body.Close())
				require.NoError(t, resp.Body.Close())
				require.Zero(t, entry.inFlight, "an empty response must release its entry exactly once on Close")
				first := send()
				_, err = io.ReadAll(first.Body)
				require.ErrorContains(t, err, "http2: protocol error")
				require.NoError(t, first.Body.Close())
				require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy), "an actual no-body response resets prior failures, but later body errors still count")
				second := send()
				_, err = io.ReadAll(second.Body)
				require.ErrorContains(t, err, "http2: protocol error")
				require.NoError(t, second.Body.Close())
				require.False(t, svc.isOpenAIHTTP2FallbackActive(proxy))
				third := send()
				_, err = io.ReadAll(third.Body)
				require.ErrorContains(t, err, "http2: protocol error")
				require.NoError(t, third.Body.Close())
				require.True(t, svc.isOpenAIHTTP2FallbackActive(proxy))
				require.Zero(t, entry.inFlight)
			})
		}
	}
}
