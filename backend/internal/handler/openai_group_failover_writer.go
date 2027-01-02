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

// openAIGroupRecovery carries only the latest eligible failure across account
// selection. A failed selection isn't a new upstream attempt. A new Forward,
// on the other hand, always replaces the previous attempt's evidence.
type openAIGroupRecovery struct {
	pending        *openAIGroupFailoverWriter
	failure        error
	headerTimeouts int
}

func (r *openAIGroupRecovery) classify(c *gin.Context, w *openAIGroupFailoverWriter, result *service.OpenAIForwardResult, err error) error {
	r.pending, r.failure = nil, nil
	if w == nil {
		return err
	}
	if !canOpenAIGroupForwardFailover(c, result, err, w) {
		if err != nil || result == nil {
			w.state.Close()
		}
		w.commit()
		return err
	}
	if c.Writer.Written() || !w.state.CanRetryForward() {
		w.commit()
		return err
	}
	r.pending, r.failure = w, err
	if w.held {
		// The adapter committed only to our bounded writer. Its status, headers
		// and body must not escape into another account's successful response.
		c.Set(service.ResponseCommittedKey, false)
	}
	if isUpstreamFailoverError(err) {
		return err
	}
	// Some adapters render the upstream error instead of returning a typed
	// failure. Enter the same account loop only after the transport and policy
	// checks above; never infer eligibility from a local HTTP status alone.
	status := c.GetInt(service.OpsUpstreamStatusCodeKey)
	if status < 400 || status > 599 {
		status = http.StatusBadGateway
	}
	return &service.UpstreamFailoverError{StatusCode: status, NextAccountAction: service.NextAccountRetry}
}

// A queue timeout during reselection is a capacity failure, but the earlier
// POST still requires transport and accounting evidence. Never downgrade it
// to a pre-dispatch miss. Slot acquisition renders its own terminal error.
func (r *openAIGroupRecovery) certify(c *gin.Context) bool {
	w := r.pending
	if w == nil || c.Writer.Written() || !canOpenAIGroupForwardFailover(c, nil, r.failure, w) ||
		!w.state.HasAlternative() || !w.state.ForwardFailure(c.Request.Context()) {
		return false
	}
	w.state.AddHeaderTimeoutRetries(r.headerTimeouts)
	return true
}

func groupAccountCapacityMiss(c *gin.Context, streamStarted bool, recovery ...*openAIGroupRecovery) bool {
	if streamStarted || c.Writer.Written() || service.HasOpsClientBusinessLimited(c) {
		return false
	}
	if len(recovery) > 0 && recovery[0].pending != nil {
		return recovery[0].certify(c)
	}
	state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	return state.HasAlternative() && state.CapacityMiss(c.Request.Context())
}

// A losing group must still render its error in case the outer coordinator
// cannot start the next group. Return true when the original error was held.
func (r *openAIGroupRecovery) exhausted(c *gin.Context, selectionErr error) bool {
	w := r.pending
	if w == nil {
		return false
	}
	if selectionErr == nil || errors.Is(selectionErr, service.ErrNoAvailableAccounts) {
		r.certify(c)
	}
	if !w.held {
		return false
	}
	service.MarkResponseCommitted(c)
	w.commit()
	return true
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
func (w *openAIGroupFailoverWriter) finish(returned bool) {
	if !returned {
		w.state.Close()
		w.commit()
	}
	if !w.held {
		w.copyHeaders()
	}
}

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
