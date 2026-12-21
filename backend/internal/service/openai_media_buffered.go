package service

import (
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// An upstream response.failed may still report charged input. Keep the
// existing client error, and carry only the observed counters to settlement.
type openAIBufferedAudioFailure struct {
	error
	usage OpenAIUsage
}

func (e *openAIBufferedAudioFailure) Unwrap() error { return e.error }

func (e *openAIBufferedAudioFailure) result(c *gin.Context, resp *http.Response, model, upstreamModel, billingModel string, tier, effort *string, started time.Time) *OpenAIForwardResult {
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

// Codex sends SSE even for stream=false. The terminal failure alone cannot
// tell us whether an earlier event already produced output or incurred usage.
func (s *OpenAIGatewayService) bufferedResponsesFailure(c *gin.Context, resp *http.Response, account *Account, passthrough bool, body, terminalType string, terminal []byte, message, model string) error {
	if c != nil && c.Request != nil && resp != nil && resp.StatusCode == http.StatusOK && account != nil && account.IsOpenAI() && !IsResponseCommitted(c) {
		ctx := c.Request.Context()
		route, _ := ctx.Value(mediaRouteKey{}).(*mediaRoute)
		if route != nil && route.required != 0 {
			payload, safe, usage := s.bufferedMediaFailurePayload(body, terminal)
			// Even a generic failure with no preceding bare error can trigger
			// the ordinary failover path below. Never replay a partial turn.
			if !safe {
				err := s.writeBufferedResponsesError(c, resp, account, passthrough, terminal, message)
				if route.required&mediaAudio != 0 && mediaStreamHasUsage(&usage) && GetOpsCyberPolicy(c) == nil {
					if hit, _, _ := detectOpenAICyberPolicy(terminal); !hit {
						return &openAIBufferedAudioFailure{error: err, usage: usage}
					}
				}
				return err
			}
			if failure := s.observeMediaEvent(ctx, c, account, model, resp.Header, payload, true); failure != nil {
				// Preserve the specific 400 and NextAccountStop on a tool receipt.
				return failure
			}
			if !route.replayable {
				return s.writeBufferedResponsesError(c, resp, account, passthrough, terminal, message)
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
