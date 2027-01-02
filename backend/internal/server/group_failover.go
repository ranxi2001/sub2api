package server

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
)

// Outside Gin: each attempt uses the SAME engine and all authentication/policy
// middleware, with a fresh context. No context-key copy or status-based replay.
func groupFailoverHandler(next http.Handler, configs ...*config.Config) http.Handler {
	forwardTimeoutHeaders := len(configs) > 0 && configs[0] != nil && configs[0].Gateway.OpenAIPassthroughAllowTimeoutHeaders
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		supported := path == "/v1/responses" || path == "/responses" || path == "/backend-api/codex/responses" || path == "/v1/chat/completions" || path == "/chat/completions"
		// GatewayPathAlias normalizes the bare paths before this handler but
		// preserves the original RequestURI. Accept only the two exact pairs;
		// do not generalize this to cleaned, encoded or repeated prefixes.
		bareAlias := (r.RequestURI == "/chat/completions" && path == "/v1/chat/completions") ||
			(r.RequestURI == "/responses" && path == "/v1/responses")
		if r.Method != http.MethodPost || !supported || r.URL.RawQuery != "" || r.URL.ForceQuery || r.URL.RawPath != "" ||
			(r.RequestURI != "" && r.RequestURI != path && !bareAlias) || !service.SafeGroupFailoverHeaders(r.Header, forwardTimeoutHeaders) {
			next.ServeHTTP(w, r)
			return
		}
		state := service.NewAPIKeyGroupFailover()
		defer state.Close()
		ctx := service.WithAPIKeyGroupFailover(r.Context(), state)
		// Each Gin attempt has its own request ID; preserve one logical client
		// correlation ID for Ops and usage records across all selected groups.
		if id, _ := ctx.Value(ctxkey.ClientRequestID).(string); strings.TrimSpace(id) == "" {
			ctx = context.WithValue(ctx, ctxkey.ClientRequestID, uuid.NewString())
		}
		request := r.Clone(ctx)
		for {
			attempt := &groupFailoverWriter{ResponseWriter: w, state: state, headers: w.Header().Clone()}
			next.ServeHTTP(attempt, request)
			// All prior admission/user/account leases have unwound here.
			if !state.CertifiedMiss() {
				if attempt.status != 0 && !attempt.committed {
					attempt.commit()
				}
				return
			}
			body := state.Next(ctx)
			if body == nil {
				attempt.commit()
				return
			}
			request = r.Clone(ctx)
			request.Body = io.NopCloser(bytes.NewReader(body))
			request.ContentLength = int64(len(body))
			request.GetBody = nil
		}
	})
}

// Only terminal errors written AFTER a handler failure certificate are held.
// Successful output and uncertified errors stream directly. The handler can
// stage a bounded Forward error until policy/accounting checks certify it.
type groupFailoverWriter struct {
	http.ResponseWriter
	state     *service.APIKeyGroupFailover
	headers   http.Header
	status    int
	body      bytes.Buffer
	committed bool
}

func (w *groupFailoverWriter) Header() http.Header { return w.headers }

func (w *groupFailoverWriter) Unwrap() http.ResponseWriter {
	if w.status != 0 && !w.committed {
		w.commit()
	}
	w.state.Close() // bypassing this observer closes retry eligibility
	return w.ResponseWriter
}

func (w *groupFailoverWriter) copyHeaders() {
	target := w.ResponseWriter.Header()
	for k := range target {
		delete(target, k)
	}
	for k, v := range w.headers {
		target[k] = append([]string(nil), v...)
	}
}

func (w *groupFailoverWriter) WriteHeader(code int) {
	if code >= 100 && code < 200 && code != http.StatusSwitchingProtocols {
		w.state.OutputStarted()
		w.copyHeaders()
		w.ResponseWriter.WriteHeader(code)
		return
	}
	if w.status != 0 {
		return
	}
	w.status = code
	if w.state.CertifiedMiss() {
		return
	}
	w.state.OutputStarted()
	w.copyHeaders()
	w.committed = true
	w.ResponseWriter.WriteHeader(code)
}

func (w *groupFailoverWriter) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	if w.state.CertifiedMiss() {
		if w.body.Len()+len(p) <= 16<<10 {
			return w.body.Write(p)
		}
		w.commit() // never buffer an unbounded/error-stream response
	}
	if !w.committed {
		w.commit()
	}
	w.state.OutputStarted()
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		w.state.Close()
	}
	return n, err
}

func (w *groupFailoverWriter) commit() {
	if w.committed {
		return
	}
	w.state.OutputStarted()
	w.copyHeaders()
	w.committed = true
	if w.status == 0 {
		w.status = http.StatusServiceUnavailable
	}
	w.ResponseWriter.WriteHeader(w.status)
	_, _ = w.ResponseWriter.Write(w.body.Bytes())
}

func (w *groupFailoverWriter) Flush() { _ = w.FlushError() }

func (w *groupFailoverWriter) FlushError() error {
	// Commit pending status/body EVEN IF a lifecycle guard already closed the
	// certificate. Unwrapping/flush must never turn a withheld 503 into 200.
	if w.status == 0 {
		w.status = http.StatusOK
	}
	w.commit()
	w.state.OutputStarted()
	err := http.NewResponseController(w.ResponseWriter).Flush()
	if err != nil {
		w.state.Close()
	}
	return err
}

func (w *groupFailoverWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.state.Close()
	if hijacker, ok := w.ResponseWriter.(http.Hijacker); ok {
		return hijacker.Hijack()
	}
	return nil, nil, fmt.Errorf("response writer does not support hijacking")
}

func (w *groupFailoverWriter) CloseNotify() <-chan bool {
	// SA1019: this wrapper must forward the wrapped writer's CloseNotifier
	// surface like the other response-writer wrappers in this codebase
	// (opsCaptureWriter, openAICompactKeepaliveWriter); it holds no *http.Request,
	// so Request.Context() is not reachable from here.
	if notifier, ok := w.ResponseWriter.(http.CloseNotifier); ok { //nolint:staticcheck // SA1019: interface forwarding, see comment above.
		return notifier.CloseNotify()
	}
	return nil
}

func (w *groupFailoverWriter) Push(target string, options *http.PushOptions) error {
	w.state.OutputStarted()
	if pusher, ok := w.ResponseWriter.(http.Pusher); ok {
		return pusher.Push(target, options)
	}
	return http.ErrNotSupported
}
