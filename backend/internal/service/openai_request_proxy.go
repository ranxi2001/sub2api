package service

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"sync"

	"github.com/Wei-Shaw/sub2api/internal/mihomo"
	"github.com/gin-gonic/gin"
)

var errOpenAIRequestProxyUnavailable = errors.New("selected OpenAI request proxies are unavailable")

type openAIRequestProxyContextKey struct{}

const openAIRequestProxyOpsKey = "openai_request_proxy_ops_route"

type openAIRequestProxyRoute struct {
	accountID   int64
	proxy       string
	lease       *mihomo.BPSLease
	mu          sync.Mutex
	bodies      []*openAIRequestProxyBody
	cancelSends []context.CancelFunc
	finished    bool
	once        sync.Once
}

// A dial timeout is a reason to recheck the selected proxy, not to replay the
// request or penalize its account. HTTP responses and caller cancellation do
// not establish proxy failure. net/http marks proxy dial errors as proxyconnect;
// other transports must identify the selected socket explicitly.
func (r *openAIRequestProxyRoute) observeFailure(ctx context.Context, resp *http.Response, err error) {
	if r == nil || r.lease == nil || resp != nil || ctx.Err() != nil || errors.Is(err, context.Canceled) {
		return
	}
	r.mu.Lock()
	finished := r.finished
	r.mu.Unlock()
	if finished {
		return
	}
	proxy, _ := url.Parse(r.proxy)
	var op *net.OpError
	for errors.As(err, &op) {
		if op.Timeout() && (op.Op == "proxyconnect" ||
			(op.Op == "dial" && op.Addr != nil && proxy != nil && op.Addr.String() == proxy.Host)) {
			r.lease.ReportConnectFailure()
			return
		}
		err = op.Err
	}
}

func (r *openAIRequestProxyRoute) bind(req *http.Request) (*http.Request, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.finished {
		return nil, errOpenAIRequestProxyUnavailable
	}
	ctx, cancel := context.WithCancel(req.Context())
	r.cancelSends = append(r.cancelSends, cancel)
	return req.WithContext(ctx), nil
}

type openAIRequestProxyBody struct {
	io.ReadCloser
	once sync.Once
	err  error
}

func (b *openAIRequestProxyBody) Close() error {
	b.once.Do(func() { b.err = b.ReadCloser.Close() })
	return b.err
}
func (r *openAIRequestProxyRoute) track(resp *http.Response) {
	if resp == nil || resp.Body == nil {
		return
	}
	b := &openAIRequestProxyBody{ReadCloser: resp.Body}
	resp.Body = b
	r.mu.Lock()
	r.bodies = append(r.bodies, b)
	closed := r.finished
	r.mu.Unlock()
	if closed {
		_ = b.Close()
	}
}

// Track feedback and retain an owned lease until its response body is consumed.
// A borrowed request scope passes nil and remains owned by the outer request.
func (r *openAIRequestProxyRoute) complete(ctx context.Context, resp *http.Response, err error, release func()) {
	r.observeFailure(ctx, resp, err)
	r.track(resp)
	if release == nil {
		return
	}
	if err != nil || resp == nil || resp.Body == nil {
		release()
		return
	}
	resp.Body = &openAIRequestProxyOwnedBody{ReadCloser: resp.Body, finish: release}
}

func (r *openAIRequestProxyRoute) finish() {
	r.once.Do(func() {
		r.mu.Lock()
		r.finished = true
		bodies := append([]*openAIRequestProxyBody(nil), r.bodies...)
		cancels := append([]context.CancelFunc(nil), r.cancelSends...)
		r.mu.Unlock()
		for _, cancel := range cancels {
			cancel()
		}
		for _, b := range bodies {
			_ = b.Close()
		}
		r.lease.Release()
	})
}

// Account tests return before their caller consumes the stream. Keep the
// request scope alive until that final body ends, closes, or is canceled.
type openAIRequestProxyOwnedBody struct {
	io.ReadCloser
	finish func()
}

func (b *openAIRequestProxyOwnedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.finish()
	}
	return n, err
}
func (b *openAIRequestProxyOwnedBody) Close() error {
	err := b.ReadCloser.Close()
	b.finish()
	return err
}

// One logical HTTP turn owns its exit across payload repairs and continuations.
// The scope ends only after Forward finishes consuming its final response.
func (s *OpenAIGatewayService) beginOpenAIRequestProxy(ctx context.Context, c *gin.Context, account *Account) (context.Context, func(), error) {
	noop := func() {}
	// Every attempt replaces attribution, including a failed acquisition after
	// another account was tried on this Gin request.
	if c != nil {
		c.Set(openAIRequestProxyOpsKey, (*openAIRequestProxyRoute)(nil))
	}
	if account == nil || !account.OpenAIRequestProxyEnabled() {
		return ctx, noop, nil
	}
	if route, _ := ctx.Value(openAIRequestProxyContextKey{}).(*openAIRequestProxyRoute); route != nil {
		if route.accountID == account.ID {
			if c != nil {
				c.Set(openAIRequestProxyOpsKey, route)
			}
			return ctx, noop, nil
		}
		return ctx, noop, writeOpenAIRequestProxyError(c, "openai_proxy_unavailable", "Selected proxy scope does not match the account")
	}
	lease, err := mihomo.AcquireBPSStaticRequestLease(ctx, account.ID, account.OpenAIRequestProxyIDs())
	if err != nil {
		if ctx.Err() != nil {
			return ctx, noop, ctx.Err()
		}
		return ctx, noop, writeOpenAIRequestProxyError(c, "openai_proxy_unavailable", "No selected proxy is ready; direct fallback is disabled")
	}
	route := &openAIRequestProxyRoute{accountID: account.ID, proxy: lease.ProxyURL, lease: lease}
	if c != nil {
		c.Set(openAIRequestProxyOpsKey, route)
	}
	release := route.finish
	stop := context.AfterFunc(ctx, release)
	return context.WithValue(ctx, openAIRequestProxyContextKey{}, route), func() { stop(); release() }, nil
}

func writeOpenAIRequestProxyError(c *gin.Context, code, message string) error {
	if c != nil && c.Writer != nil && !c.Writer.Written() {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": gin.H{"type": "upstream_error", "code": code, "message": message}})
	}
	return errOpenAIRequestProxyUnavailable
}

func openAIRequestProxyFromContext(ctx context.Context, accountID int64) (*openAIRequestProxyRoute, bool) {
	route, _ := ctx.Value(openAIRequestProxyContextKey{}).(*openAIRequestProxyRoute)
	return route, route != nil && route.accountID == accountID && route.proxy != ""
}

// ValidateOpenAIRequestProxyEgress lets transport adapters preserve a lease
// created by the gateway without exposing a way to create or replace it.
// The boolean distinguishes an ordinary request from an active scoped route.
func ValidateOpenAIRequestProxyEgress(ctx context.Context, accountID int64, proxyURL string) (bool, error) {
	if ctx == nil {
		return false, nil
	}
	route, _ := ctx.Value(openAIRequestProxyContextKey{}).(*openAIRequestProxyRoute)
	if route == nil {
		return false, nil
	}
	route.mu.Lock()
	defer route.mu.Unlock()
	if route.finished || route.accountID != accountID || route.proxy == "" || route.proxy != proxyURL {
		return true, errOpenAIRequestProxyUnavailable
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	return true, nil
}
