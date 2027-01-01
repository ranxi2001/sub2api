package service

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// Chat Completions shares the APIKeyGroupFailover replay coordinator with
// /v1/responses. The helpers below keep the three Chat readers (raw Chat, the
// Responses bridge and their buffered forms) on one set of replay guards: a
// group may be replayed only before any client output, upstream usage or
// request-scoped policy verdict exists. Nothing here changes behavior while
// the switch is off; every helper is gated by activeChatGroupFailover.

// beginChatGroupForward resets transport evidence and the completion markers
// before the local checks of a Forward attempt. Opaque transports and durable
// regional holds cannot migrate and end replay eligibility at once.
func (s *OpenAIGatewayService) beginChatGroupForward(ctx context.Context, c *gin.Context, account *Account) {
	group := APIKeyGroupFailoverFromContext(ctx)
	if !group.Active() {
		return
	}
	group.beginUpstreamAttempt()
	resetGroupFailoverCompletion(c)
	if account.Platform != PlatformOpenAI || account.IsCopilotSDKEnabled() || s.regionalMetering != nil || (s.cfg != nil && s.cfg.Runtime.RegionalAuthFile != "") {
		group.Close()
	}
}

// The compatibility readers are also used for other protocols. Limit replay
// and completion tracking to the Chat request admitted by the middleware.
func activeChatGroupFailover(c *gin.Context, account *Account) *APIKeyGroupFailover {
	if c == nil || c.Request == nil || c.Request.URL == nil {
		return nil
	}
	switch c.Request.URL.Path {
	case "/v1/chat/completions", "/chat/completions":
	default:
		return nil
	}
	group := APIKeyGroupFailoverFromContext(c.Request.Context())
	if account == nil || account.Platform != PlatformOpenAI || !group.Active() {
		return nil
	}
	return group
}

// chatGroupErrorMeta is the billing identity of the attempt that met an
// upstream HTTP error: the final outbound tier/effort and the Chat endpoint.
type chatGroupErrorMeta struct {
	model, billingModel, upstreamModel string
	tier, effort                       *string
	endpoint                           string
	stream                             bool
	start                              time.Time
}

// chatGroupMeteredError applies the shared HTTP-error replay filter before
// compatibility retries and before the ordinary error handler discards the
// body. Metered, incomplete and policy-terminal bodies end replay eligibility
// and keep the Chat Completions error envelope; observed usage stays billable
// with the attempt's own tier, effort and response evidence.
func (s *OpenAIGatewayService) chatGroupMeteredError(c *gin.Context, account *Account, resp *http.Response, body []byte, complete bool, meta chatGroupErrorMeta) (*OpenAIForwardResult, error) {
	if activeChatGroupFailover(c, account) == nil {
		return nil, nil
	}
	metered, terminal := groupFailoverHTTPError(c, account, resp, body, complete)
	if !terminal {
		return nil, nil
	}
	_, err := s.handleChatCompletionsErrorResponse(resp, c, account, meta.billingModel)
	if metered == nil || GetOpsCyberPolicy(c) != nil {
		return nil, err // no usage, or the dedicated policy accounting path
	}
	partial := metered.result(c, resp, meta.model, meta.upstreamModel, meta.billingModel, meta.tier, meta.effort, meta.start)
	partial.Stream = meta.stream
	// The shared builder stamps the Responses endpoint; raw Chat keeps its own.
	if partial.UpstreamEndpoint != meta.endpoint {
		partial.UpstreamEndpoint = meta.endpoint
		SetActualOpenAIUpstreamEndpoint(c, meta.endpoint)
	}
	return partial, err
}

// chatErrorHasOutput reports content or token counters inside an error
// envelope: such a failure did real work and must not be replayed.
func chatErrorHasOutput(body []byte) bool {
	for _, path := range []string{"choices.0", "output.0", "response.output.0", "output_text", "delta", "usage.total_tokens", "response.usage.total_tokens"} {
		if value := gjson.GetBytes(body, path); value.Exists() && value.Type != gjson.Null && value.String() != "" && value.String() != "0" {
			return true
		}
	}
	return false
}

// chatGroupObserveFrame records the response evidence of one complete, valid
// error frame. Only the enabled path stages such frames past the ordinary
// chunk observe; the switch-off path keeps its original observation.
func chatGroupObserveFrame(group *APIKeyGroupFailover, observer *upstreamResponseModelObserver, payload []byte) {
	if group != nil {
		observer.ObserveOpenAI(payload, "")
	}
}

// chatGroupFirstError decides whether an upstream error frame received before
// any client output moves to the next group. Usage or output carried by the
// frame is recorded on the group and settles; it is never replayed.
func (s *OpenAIGatewayService) chatGroupFirstError(c *gin.Context, group *APIKeyGroupFailover, account *Account, usage *OpenAIUsage, data []byte, requestID, upstreamModel string, headers http.Header, committed bool) *UpstreamFailoverError {
	if group == nil {
		return nil
	}
	if observed, ok := extractOpenAIUsageFromJSONBytes(data); ok && mediaStreamHasUsage(&observed) {
		*usage = observed
	}
	group.observeProgress(usage, chatErrorHasOutput(data))
	MarkOpenAIUpstreamSafetyEvent(c, http.StatusOK, data, requestID)
	if committed || c.Writer.Written() || mediaStreamHasUsage(usage) || chatErrorHasOutput(data) || !group.HasAlternative() || GetOpsOpenAISafety(c) != nil {
		return nil
	}
	message := extractOpenAISSEErrorMessage(data)
	if !openAIStreamErrorEventShouldFailover(data, message) {
		return nil
	}
	return s.newOpenAIStreamFailoverErrorWithModel(c, account, false, requestID, data, message, upstreamModel, headers)
}

// chatGroupUsageUpdate reports whether a later usage chunk may replace the
// usage already staged: never downgrade a metered stream to zero.
func chatGroupUsageUpdate(group *APIKeyGroupFailover, usage *OpenAIUsage, observed *OpenAIUsage) bool {
	return group == nil || !mediaStreamHasUsage(usage) || mediaStreamHasUsage(observed)
}

// chatGroupRawChunk records the staged output/usage of a raw Chat chunk and
// reports whether it is a clean stop finish.
func chatGroupRawChunk(group *APIKeyGroupFailover, usage *OpenAIUsage, payload string, observe bool) bool {
	if group == nil {
		return false
	}
	if observe {
		group.observeProgress(usage, !gjson.Valid(payload) || chatErrorHasOutput([]byte(payload)))
	}
	return gjson.Valid(payload) && gjson.Get(payload, "choices.0.finish_reason").String() == "stop"
}

// chatGroupMarkJSONCompleted publishes affinity only for a validated Chat
// Completions success body; a bare 200 or a partial usage is no completion.
func chatGroupMarkJSONCompleted(c *gin.Context, group *APIKeyGroupFailover, account *Account, body []byte) {
	if group == nil || !gjson.ValidBytes(body) || gjson.GetBytes(body, "error").Value() != nil ||
		!gjson.GetBytes(body, "choices.0.message").IsObject() || gjson.GetBytes(body, "choices.0.finish_reason").String() != "stop" {
		return
	}
	c.Set(groupFailoverJSONCompletedAccount, account.ID)
}

// chatGroupMarkStreamCompleted mirrors it for a delivered raw stream.
func chatGroupMarkStreamCompleted(c *gin.Context, group *APIKeyGroupFailover, account *Account, completed bool) {
	if group != nil && completed {
		c.Set(groupFailoverStreamCompletedAccount, account.ID)
		MarkOpsStreamCompleted(c, account.ID)
	}
}

// chatGroupRawStreamEnd classifies a raw stream that stopped before its
// terminal chunk while replay is still possible: a complete metered error
// frame settles, a silent idle/timeout/reset may replay in the next group.
type chatGroupRawStreamEnd struct {
	group            *APIKeyGroupFailover
	usage            *OpenAIUsage
	scanErr          *error // a pump idle timeout becomes the SSE idle error
	normalizationErr error
	firstError       *UpstreamFailoverError // a retryable frame caught before any output
	meteredError     bool                   // a complete error frame is still staged
	pendingErrorData []string
	semantic         bool // output written, client gone or a terminal seen
}

// classify returns handled=true with the final outcome; settle wraps the
// caller's result builder so staged usage stays billable.
func (e chatGroupRawStreamEnd) classify(c *gin.Context, settle func(error) (*OpenAIForwardResult, error)) (*OpenAIForwardResult, error, bool) {
	if e.firstError != nil {
		return nil, e.firstError, true
	}
	if e.group == nil {
		return nil, nil, false
	}
	if e.meteredError {
		// A reset before the blank SSE delimiter can still follow a full
		// metered error object. Do not classify it as an empty stream.
		if observed, ok := extractOpenAIUsageFromJSONBytes([]byte(strings.Join(e.pendingErrorData, "\n"))); ok && mediaStreamHasUsage(&observed) {
			*e.usage = observed
		}
		out, err := settle(newOpenAIUpstreamStreamReadError(ErrOpenAIUpstreamStreamTruncated))
		return out, err, true
	}
	if e.normalizationErr != nil {
		out, err := settle(newOpenAIUpstreamStreamReadError(e.normalizationErr))
		return out, err, true
	}
	if errors.Is(*e.scanErr, errAnthropicNativeStreamIdle) {
		*e.scanErr = errOpenAISSEIdle
	}
	if failure := groupFailoverSilentStreamError(c, *e.scanErr, e.usage, e.semantic); failure != nil {
		return nil, failure, true
	}
	var timeout *apiKeyGroupAttemptTimeout
	if errors.As(*e.scanErr, &timeout) {
		out, err := settle(newOpenAIUpstreamStreamReadError(*e.scanErr))
		return out, err, true
	}
	return nil, nil, false
}

// Responses may deliver useful output or progressive usage before a failure,
// even when Chat has not yet sent any byte. Track those frames before the
// typed terminal DTO can replace the progressive counters with zeroes.
type chatGroupProgress struct {
	group   *APIKeyGroupFailover
	c       *gin.Context
	account *Account
	blocked bool
	usage   OpenAIUsage
}

func newChatGroupProgress(c *gin.Context, account *Account) chatGroupProgress {
	return chatGroupProgress{group: activeChatGroupFailover(c, account), c: c, account: account}
}

// observers feeds the buffered Responses reader; nil disables the hook.
func (p *chatGroupProgress) observers() []func(string) {
	if p == nil || p.group == nil {
		return nil
	}
	return []func(string){p.observe}
}

// usageOr returns the progressive usage when the typed terminal DTO lost it.
func (p *chatGroupProgress) usageOr(usage OpenAIUsage) OpenAIUsage {
	if p != nil && p.group != nil && !mediaStreamHasUsage(&usage) {
		return p.usage
	}
	return usage
}

func (p *chatGroupProgress) observe(payload string) {
	if p == nil || p.group == nil {
		return
	}
	data := []byte(payload)
	if observed, ok := extractOpenAIUsageFromJSONBytes(data); ok && mediaStreamHasUsage(&observed) {
		p.usage = observed
	}
	kind := gjson.Get(payload, "type").String()
	if isOpenAICompatResponsesTerminalEvent(kind) {
		observeGroupFailoverStreamTerminal(p.c, p.account, data)
	}
	if p.blocked {
		return
	}
	semantic := !gjson.Valid(payload) || chatErrorHasOutput(data) || (kind != "error" && kind != "response.failed" && openAIStreamDataStartsClientOutput(payload, kind))
	if semantic || mediaStreamHasUsage(&p.usage) {
		p.blocked = true
		p.group.observeProgress(&p.usage, semantic)
	}
}

// markChatGroupStagedResult flags a result returned together with an error as a
// metered failure: billable, never replayed, never a successful SLA sample.
func markChatGroupStagedResult(result *OpenAIForwardResult, err error) {
	if result != nil && err != nil {
		result.ObservedUsageOnError = true
		result.SLAExcluded = true
	}
}

var errOpenAIUpstreamResponseFailed = errors.New("upstream response failed")

// settleChatGroupBufferedError keeps a metered error body's response as sent,
// but hands it to the handler as a metered failure rather than a success.
func settleChatGroupBufferedError(result *OpenAIForwardResult, meteredError bool) (*OpenAIForwardResult, error) {
	if meteredError {
		markChatGroupStagedResult(result, errOpenAIUpstreamResponseFailed)
		return result, errOpenAIUpstreamResponseFailed
	}
	return result, nil
}

// applyChatGroupPartialBillingMeta settles a staged bridge partial with the
// same final outbound tier/effort as a success of this attempt, and with the
// response model/tier evidence the observer saw on the frames. Results built
// by the stream/buffered readers already carry those fields; a reader that
// returns its own result (context rejection) receives them here.
func applyChatGroupPartialBillingMeta(c *gin.Context, result *OpenAIForwardResult, body []byte, upstreamModel, billingModel, originalModel string) {
	result.ServiceTier = resolvedOpenAIUpstreamServiceTier(c, extractOpenAIServiceTierFromBody(body))
	result.ReasoningEffort = ApplyThinkingEnabledFallback(extractOpenAIReasoningEffortFromBody(body, upstreamModel, billingModel, originalModel), body, upstreamModel)
	result.UpstreamResponseModel = observedUpstreamResponseModel(c)
	result.UpstreamResponseModelConflict = observedUpstreamResponseModelConflict(c)
	result.UpstreamResponseServiceTier = observedUpstreamResponseServiceTier(c)
}

// stageFailure attaches staged output/usage to an error return so the handler
// settles it instead of replaying or discarding the attempt. staged returns
// nil when nothing billable was observed.
func (p *chatGroupProgress) stageFailure(result **OpenAIForwardResult, resultErr *error, staged func() *OpenAIForwardResult) {
	if p == nil || p.group == nil {
		return
	}
	if *result == nil && *resultErr != nil {
		*result = staged()
	}
	if *result == nil {
		return
	}
	markChatGroupStagedResult(*result, *resultErr)
	if !mediaStreamHasUsage(&(*result).Usage) {
		(*result).Usage = p.usage
	}
}

// markJSONCompleted publishes affinity only for a validated response.completed.
func (p *chatGroupProgress) markJSONCompleted(status, terminalEventType string, failed bool, terminalRawPayload []byte) {
	if p == nil || p.group == nil || status != "completed" || terminalEventType != "response.completed" || failed || gjson.GetBytes(terminalRawPayload, "error").Value() != nil {
		return
	}
	p.c.Set(groupFailoverJSONCompletedAccount, p.account.ID)
}

// finishReadFailure observes the last partial frame, then replays a silent
// stream failure (no output, usage or client write) in the next group.
func (p *chatGroupProgress) finishReadFailure(err error, parser *openAICompatSSEFrameParser, usage *OpenAIUsage, semantic bool) *UpstreamFailoverError {
	if p == nil || p.group == nil {
		return nil
	}
	if frame, ok := parser.Finish(); ok {
		p.observe(openAICompatPayloadWithEventType(frame.Data, frame.EventType))
	}
	return groupFailoverSilentStreamError(p.c, err, usage, p.blocked || semantic)
}

// replayTruncated reports whether a stream that ended without a terminal
// event may still move to the next group.
func (p *chatGroupProgress) replayTruncated(usage *OpenAIUsage, committed bool) bool {
	return p != nil && p.group != nil && !p.blocked && !mediaStreamHasUsage(usage) && !committed && !p.c.Writer.Written() && p.group.HasAlternative()
}

// beginHeartbeat suppresses keepalive comments while the group window can
// still replay; the first beat commits this group.
func (p *chatGroupProgress) beginHeartbeat() bool {
	return p == nil || p.group == nil || p.group.BeginHeartbeat()
}

// markStreamCompleted publishes affinity only for a delivered response.completed.
func (p *chatGroupProgress) markStreamCompleted(delivered bool) {
	if p != nil && p.group != nil && delivered && p.c.GetInt64(groupFailoverStreamCompletedAccount) == p.account.ID {
		MarkOpsStreamCompleted(p.c, p.account.ID)
	}
}
