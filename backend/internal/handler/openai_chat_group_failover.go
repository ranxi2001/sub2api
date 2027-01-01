package handler

import (
	"context"
	"errors"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

// Chat Completions keeps its existing audit → reservation → selection order;
// cross-group replay only wraps the Forward call itself. The helpers here hold
// the attempt-scoped pieces so the handler loop stays a sequence of one-line
// hooks mirroring the /v1/responses handler.

// prepareChatGroupFailover admits only OpenAI text groups on the stateless
// Chat path and bounds streaming silence across all groups. Composite pools,
// other platforms and stateful shapes keep their original single-group flow.
func prepareChatGroupFailover(c *gin.Context, apiKey *service.APIKey, requestPlatform string) *service.APIKeyGroupFailover {
	groupFailover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	if !groupFailover.Active() {
		return groupFailover
	}
	if requestPlatform != service.PlatformOpenAI || apiKey.Group == nil || apiKey.Group.Platform != service.PlatformOpenAI || compositePoolAttemptPolicyApplies(c, apiKey) {
		groupFailover.Close()
		return groupFailover
	}
	groupFailover.StartResponseWindow(c.Request.Context(), service.APIKeyGroupFailoverResponseWindow)
	return groupFailover
}

// chatGroupCapacityMiss certifies a pure local capacity miss of the first
// selection: nothing reached the upstream, nothing was written and no policy
// verdict exists, so the next group may serve the same request.
func chatGroupCapacityMiss(c *gin.Context, groupFailover *service.APIKeyGroupFailover, selection *service.AccountSelectionResult, err error, streamStarted bool) bool {
	return selection == nil && errors.Is(err, service.ErrNoAvailableAccounts) && !streamStarted && !c.Writer.Written() &&
		groupFailover.HasAlternative() && !service.HasOpsClientBusinessLimited(c) && groupFailover.CapacityMiss(c.Request.Context())
}

// chatGroupForwardStage wraps one Forward call with the bounded error writer.
// The writer holds a terminal error until the attempt is certified; a Forward
// that does not return (panic, abort) can never certify a replay.
type chatGroupForwardStage struct {
	gateway  *service.OpenAIGatewayService
	writer   *openAIGroupFailoverWriter // nil: this attempt cannot be replayed
	original gin.ResponseWriter
	returned bool
}

func (h *OpenAIGatewayHandler) beginChatGroupForward(c *gin.Context, account *service.Account, streamStarted bool) *chatGroupForwardStage {
	stage := &chatGroupForwardStage{gateway: h.gatewayService, original: c.Writer}
	groupFailover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	if groupFailover.Active() && account.Platform == service.PlatformOpenAI && !account.IsCopilotSDKEnabled() && !streamStarted && !c.Writer.Written() {
		stage.writer = newOpenAIGroupFailoverWriter(c.Writer, groupFailover)
		c.Writer = stage.writer
	}
	return stage
}

// forward runs the attempt; a normal return keeps the staged error available.
func (s *chatGroupForwardStage) forward(ctx context.Context, c *gin.Context, account *service.Account, body []byte, promptCacheKey, defaultMappedModel string) (*service.OpenAIForwardResult, error) {
	result, err := s.gateway.ForwardAsChatCompletions(ctx, c, account, body, promptCacheKey, defaultMappedModel)
	s.returned = true
	return result, err
}

// finish restores the handler writer once Forward has unwound.
func (s *chatGroupForwardStage) finish(c *gin.Context) {
	if s.writer == nil {
		return
	}
	c.Writer = s.original
	if !s.returned {
		s.writer.state.Close()
		s.writer.commit()
	}
	s.writer.copyHeaders()
}

// replayChatGroupNext runs right after Forward. Header-timeout surcharges of
// earlier attempts accrue on the result; then the attempt is certified before
// any same-account delay or reselection. The next group runs only without
// output, usage or a policy verdict (shared check). Otherwise the within-group
// account loop keeps its held error and its retries. Returns true when the
// handler must stop because the held error is the final response of this attempt.
func (h *OpenAIGatewayHandler) replayChatGroupNext(c *gin.Context, s *chatGroupForwardStage, account *service.Account, reqModel string, result *service.OpenAIForwardResult, err error, streamStarted bool) bool {
	state := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	if result != nil {
		result.HeaderTimeoutRetries += state.HeaderTimeoutRetries()
	}
	if s.writer == nil {
		return false
	}
	state = s.writer.state
	immediate := !streamStarted && !c.Writer.Written() && state.HasAlternative() &&
		canOpenAIGroupForwardFailover(c, result, err, s.writer) && state.ForwardFailure(c.Request.Context())
	s.writer.commit()
	if !immediate {
		return false
	}
	var failure *service.UpstreamFailoverError
	if errors.As(err, &failure) {
		if failure.HeaderTimeoutSubmitted {
			state.AddHeaderTimeoutRetries(1)
		}
		if failure.ShouldReportAccountScheduleFailure() {
			h.gatewayService.ReportOpenAIAccountScheduleResult(account, openAIAccountScheduleModel(c, account, reqModel, false, nil), false, nil, err)
		}
		if !c.Writer.Written() {
			h.handleFailoverExhausted(c, failure, false)
		}
	} else if !c.Writer.Written() {
		h.ensureForwardErrorResponse(c, false)
	}
	return true
}

// settleStagedChatUsage ends the attempt when Forward returned staged output or
// usage together with a failover error: it is billable and never replayed,
// even on the last group where ordinary failures still rotate accounts.
func (h *OpenAIGatewayHandler) settleStagedChatUsage(c *gin.Context, s *chatGroupForwardStage, result *service.OpenAIForwardResult, err error, writerSizeBeforeForward int, streamStarted bool, submit func(*service.OpenAIForwardResult)) bool {
	if s.writer == nil || result == nil || !isUpstreamFailoverError(err) {
		return false
	}
	submit(result)
	if !openAIForwardErrorAlreadyCommunicated(c, writerSizeBeforeForward, err) {
		h.ensureForwardErrorResponse(c, streamStarted)
	}
	return true
}
