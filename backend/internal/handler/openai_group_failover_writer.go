package handler

import (
	"bufio"
	"bytes"
	"errors"
	"net"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Policy/authentication failures and partial usage remain terminal even when
// the administrator opts into replaying upstream/transport failures.
func canOpenAIGroupForwardFailover(c *gin.Context, result *service.OpenAIForwardResult, err error, w *openAIGroupFailoverWriter) bool {
	if result != nil || c.Request.Context().Err() != nil || service.IsTerminalOpenAIHTTPPhaseError(err) || (err == nil && !w.held) || service.InflightReservationFromContext(c.Request.Context()).Uncertain() || service.TeamRequestFromContext(c.Request.Context()).Uncertain() {
		return false
	}
	if service.IsOpsRequestScopedError(c) || service.IsUpstreamModerationDenied(err) || service.GetOpsCyberPolicy(c) != nil || service.GetOpsOpenAISafety(c) != nil || service.HasOpsClientBusinessLimited(c) || service.IsReasoningEffortPolicyDenied(err) || service.IsOpenAIRPMError(err) || errors.Is(err, service.ErrCodexTicketResponseRejected) || service.IsOpenAITurnAdmissionError(err) || service.OpenAIAgentRecoveryNoReplay(c.Request.Context()) {
		return false
	}
	var recovery *service.OpenAIAgentRecoveryError
	var blocked *service.OpenAIFastBlockedError
	var failover *service.UpstreamFailoverError
	if errors.As(err, &failover) && (!failover.ShouldRetryNextAccount() || failover.Reason == service.OpenAIRequestFilteredReason || failover.SameAccountRetryOnly()) {
		return false
	}
	return !errors.As(err, &recovery) && !errors.As(err, &blocked)
}

// Hold only bounded terminal errors produced inside Forward, until its result
// and policy markers can be inspected. Success, flush, hijack and observer
// bypasses immediately end cross-group eligibility. This is not stream replay.
type openAIGroupFailoverWriter struct {
	gin.ResponseWriter
	state   *service.APIKeyGroupFailover
	headers http.Header
	status  int
	size    int
	body    bytes.Buffer
	held    bool
}

func newOpenAIGroupFailoverWriter(w gin.ResponseWriter, state *service.APIKeyGroupFailover) *openAIGroupFailoverWriter {
	return &openAIGroupFailoverWriter{ResponseWriter: w, state: state, headers: w.Header().Clone(), size: -1}
}

func (w *openAIGroupFailoverWriter) Header() http.Header { return w.headers }
func (w *openAIGroupFailoverWriter) Status() int {
	if w.status != 0 {
		return w.status
	}
	return w.ResponseWriter.Status()
}
func (w *openAIGroupFailoverWriter) Size() int {
	if w.held {
		return w.size
	}
	return w.ResponseWriter.Size()
}
func (w *openAIGroupFailoverWriter) Written() bool { return w.Size() >= 0 }
func (w *openAIGroupFailoverWriter) copyHeaders() {
	dst := w.ResponseWriter.Header()
	for key := range dst {
		delete(dst, key)
	}
	for key, values := range w.headers {
		dst[key] = append([]string(nil), values...)
	}
}
func (w *openAIGroupFailoverWriter) WriteHeader(status int) {
	if w.Written() {
		return
	}
	w.status = status
	if status >= 400 && status <= 599 && w.state.Active() {
		w.held = true
		return
	}
	w.held = false
	w.state.OutputStarted()
	w.copyHeaders()
	w.ResponseWriter.WriteHeader(status)
}
func (w *openAIGroupFailoverWriter) WriteHeaderNow() {
	if w.held {
		if w.size < 0 {
			w.size = 0
		}
		return
	}
	w.state.OutputStarted()
	w.copyHeaders()
	w.ResponseWriter.WriteHeaderNow()
}
func (w *openAIGroupFailoverWriter) Write(p []byte) (int, error) {
	if w.held {
		if w.body.Len()+len(p) <= 16<<10 {
			if w.size < 0 {
				w.size = 0
			}
			n, err := w.body.Write(p)
			w.size += n
			return n, err
		}
		w.state.Close()
		w.commit()
	}
	w.state.OutputStarted()
	w.copyHeaders()
	n, err := w.ResponseWriter.Write(p)
	if err != nil || n != len(p) {
		w.state.Close()
	}
	return n, err
}
func (w *openAIGroupFailoverWriter) WriteString(s string) (int, error) { return w.Write([]byte(s)) }
func (w *openAIGroupFailoverWriter) commit() {
	if !w.held {
		return
	}
	w.copyHeaders()
	w.ResponseWriter.WriteHeader(w.status)
	if w.size >= 0 {
		_, _ = w.ResponseWriter.Write(w.body.Bytes())
	}
	w.held = false
}
func (w *openAIGroupFailoverWriter) Flush() { _ = w.FlushError() }
func (w *openAIGroupFailoverWriter) FlushError() error {
	w.state.OutputStarted()
	w.commit()
	w.copyHeaders()
	err := service.FlushGatewayResponse(w.ResponseWriter)
	if err != nil {
		w.state.Close()
	}
	return err
}
func (w *openAIGroupFailoverWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	w.state.Close()
	w.commit()
	return w.ResponseWriter.Hijack()
}
func (w *openAIGroupFailoverWriter) Unwrap() http.ResponseWriter {
	w.state.Close()
	w.commit()
	return w.ResponseWriter
}
func (w *openAIGroupFailoverWriter) Pusher() http.Pusher {
	w.state.Close()
	w.commit()
	return w.ResponseWriter.Pusher()
}
