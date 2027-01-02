package service

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// An upstream response.failed may still report charged input. Keep the
// existing client error, and carry only the observed counters to settlement.
type openAIMeteredFailure struct {
	error
	usage OpenAIUsage
}

func (e *openAIMeteredFailure) Unwrap() error { return e.error }

func (e *openAIMeteredFailure) result(c *gin.Context, resp *http.Response, model, upstreamModel, billingModel string, tier, effort *string, started time.Time) *OpenAIForwardResult {
	result := &OpenAIForwardResult{
		RequestID:                     resp.Header.Get("x-request-id"),
		UpstreamHeaders:               resp.Header,
		ResponseHeaders:               resp.Header,
		Usage:                         e.usage,
		Model:                         model,
		UpstreamModel:                 upstreamModel,
		BillingModel:                  billingModel,
		UpstreamResponseModel:         observedUpstreamResponseModel(c),
		UpstreamResponseModelConflict: observedUpstreamResponseModelConflict(c),
		UpstreamResponseServiceTier:   observedUpstreamResponseServiceTier(c),
		ServiceTier:                   resolvedOpenAIUpstreamServiceTier(c, tier),
		ReasoningEffort:               effort,
		Duration:                      time.Since(started),
		ObservedUsageOnError:          true,
		SLAExcluded:                   true,
	}
	stampOpenAIResponsesUpstreamEndpoint(c, result)
	return result
}

// Both Responses adapters inspect the same bounded rejection before their
// protocol retries. Restore it for the normal client-facing error handler.
func (s *OpenAIGatewayService) peekResponsesRejection(resp *http.Response, account *Account) ([]byte, bool) {
	body, complete := s.readUpstreamErrorBodyWithIntegrity(resp)
	body = guardIncompleteWallet403(account, resp.StatusCode, body, complete)
	_ = resp.Body.Close()
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return body, complete
}

// Metered errors bypass the success path. Read the final outbound body, not
// the request as it was before policy filtering or an effort fallback.
func (e *openAIMeteredFailure) httpResult(c *gin.Context, resp *http.Response, body []byte, stream bool, model, upstream, billing string, started time.Time) *OpenAIForwardResult {
	if e == nil || GetOpsCyberPolicy(c) != nil {
		return nil
	}
	effort := extractOpenAIReasoningEffortFromBody(body, upstream, billing, model)
	effort = ApplyThinkingEnabledFallback(effort, body, upstream)
	result := e.result(c, resp, model, upstream, billing, extractOpenAIServiceTierFromBody(body), effort, started)
	result.Stream = stream
	return result
}

// These rejections can be rendered as a generic upstream error by an adapter.
// Check the original payload, not the sanitized downstream status or text.
func groupFailoverTerminalHTTPError(account *Account, status int, body []byte) bool {
	if isOpenAIUpstreamSessionBlocked(body) || isSIWCEligibilityRejection(account, status, body) ||
		isClaudeSafeguardForAccount(account, status, body) || isOpenAIUpstreamSafetyRefusal(status, body) {
		return true
	}
	if hit, _, _ := detectOpenAICyberPolicy(body); hit {
		return true
	}
	return status == http.StatusBadRequest && isOpenAIStreamDeterministicClientError(body, extractUpstreamErrorMessage(body))
}

// HTTP rejections can carry chargeable tokens before either Responses adapter
// reaches its normal usage parser. Do not discard those on an account retry.
func groupFailoverHTTPError(c *gin.Context, account *Account, resp *http.Response, body []byte, complete bool) (*openAIMeteredFailure, bool) {
	state := APIKeyGroupFailoverFromContext(c.Request.Context())
	if !state.Active() {
		return nil, false
	}
	usage, _ := extractOpenAIUsageFromJSONBytes(body)
	if complete && !mediaStreamHasUsage(&usage) && !chatErrorHasOutput(body) && !groupFailoverTerminalHTTPError(account, resp.StatusCode, body) {
		return nil, false
	}
	state.Close()
	if !complete || !mediaStreamHasUsage(&usage) {
		return nil, true
	}
	// Keep response and outbound tiers separate until the account's billing
	// policy resolves them. Mirror the usage parser's compatible data envelope.
	if !gjson.GetBytes(body, "usage").Exists() && !gjson.GetBytes(body, "response.usage").Exists() {
		body = []byte(gjson.GetBytes(body, "data").Raw)
	}
	observer := upstreamResponseModelObserverFromContext(c)
	if observer == nil {
		observer = beginUpstreamResponseModelObservation(c)
	}
	observer.ObserveOpenAI(body, "")
	return &openAIMeteredFailure{usage: usage}, true
}

// Codex sends SSE even for stream=false. The terminal failure alone cannot
// tell us whether an earlier event already produced output or incurred usage.
func (s *OpenAIGatewayService) bufferedResponsesFailure(c *gin.Context, resp *http.Response, account *Account, passthrough bool, body, terminalType string, terminal []byte, message, model string) error {
	if c != nil && c.Request != nil && resp != nil && resp.StatusCode == http.StatusOK && account != nil && account.IsOpenAI() && !IsResponseCommitted(c) {
		ctx := c.Request.Context()
		route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
		group := APIKeyGroupFailoverFromContext(ctx)
		if group.Active() || (route != nil && route.required != 0) {
			payload, safe, usage := s.bufferedMediaFailurePayload(body, terminal)
			// Even a generic failure with no preceding bare error can trigger
			// the ordinary failover path below. Never replay a partial turn.
			if !safe || (group.Active() && isOpenAIUpstreamSessionBlocked(terminal)) {
				settle := group.Active() || (route != nil && route.required&mediaAudio != 0)
				group.Close()
				err := s.writeBufferedResponsesError(c, resp, account, passthrough, terminal, message)
				if settle && mediaStreamHasUsage(&usage) && GetOpsCyberPolicy(c) == nil {
					if hit, _, _ := detectOpenAICyberPolicy(terminal); !hit {
						return &openAIMeteredFailure{error: err, usage: usage}
					}
				}
				return err
			}
			if route != nil && route.required != 0 {
				if failure := s.observeMediaEvent(ctx, c, account, model, resp.Header, payload, true); failure != nil {
					// Preserve the specific 400 and NextAccountStop on a tool receipt.
					return failure
				}
				if !route.replayable {
					return s.writeBufferedResponsesError(c, resp, account, passthrough, terminal, message)
				}
			}
		}
	}
	if failure := s.nonStreamingTerminalFailureFailover(c, resp, account, passthrough, terminalType, terminal, message, model); failure != nil {
		return failure
	}
	return s.writeBufferedResponsesError(c, resp, account, passthrough, terminal, message)
}

func (s *OpenAIGatewayService) writeBufferedResponsesError(c *gin.Context, resp *http.Response, account *Account, passthrough bool, terminal []byte, message string) error {
	if s.writeOpenAIContextLimitError(resp, c, account, terminal, passthrough) {
		return fmt.Errorf("non-streaming openai context limit: %s", message)
	}
	err := s.writeOpenAINonStreamingProtocolError(resp, c, account, terminal, message)
	if passthrough && account != nil && account.IsGrok() && isGrokContentPolicyRejection(http.StatusForbidden, terminal) {
		return &grokContentPolicyError{message: message}
	}
	return err
}

func (s *OpenAIGatewayService) bufferedMediaFailurePayload(body string, terminal []byte) ([]byte, bool, OpenAIUsage) {
	var usage OpenAIUsage
	var bare []byte
	safe := true
	failed := false
	forEachOpenAISSEFrame(body, func(kind string, data []byte) {
		if failed || !gjson.ValidBytes(data) {
			safe = false
			return
		}
		// Reuse the normal SSE parser. Snapshots are cumulative, so never
		// sum a progressive counter with the final authoritative counter.
		s.parseSSEUsageBytesWithType(data, kind, &usage)
		switch kind {
		case "error":
			if bare != nil {
				safe = false
			}
			bare = data
		case "response.failed":
			failed = true
		case "response.created", "response.queued", "response.in_progress":
			// These frames may contain partial output or usage snapshots.
		default:
			// Includes text/reasoning deltas, tool events and other terminals.
			safe = false
		}
		for _, field := range gjson.GetManyBytes(data, "usage", "response.usage", "data.usage", "data.response.usage", "output_text", "response.output_text", "delta", "item") {
			if field.Exists() && field.Type != gjson.Null {
				safe = false
			}
		}
		for _, output := range gjson.GetManyBytes(data, "output", "response.output") {
			if output.Exists() && output.Type != gjson.Null && (!output.IsArray() || len(output.Array()) > 0) {
				safe = false
			}
		}
	})
	return mediaFailurePayload(terminal, bare), safe, usage
}
