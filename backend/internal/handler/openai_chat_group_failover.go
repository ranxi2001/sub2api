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
// Chat path. Composite pools, other platforms and stateful shapes keep their
// original single-group flow.
func prepareChatGroupFailover(c *gin.Context, apiKey *service.APIKey, requestPlatform string) *service.APIKeyGroupFailover {
	groupFailover := service.APIKeyGroupFailoverFromContext(c.Request.Context())
	if !groupFailover.Active() {
		return groupFailover
	}
	if requestPlatform != service.PlatformOpenAI || apiKey.Group == nil || apiKey.Group.Platform != service.PlatformOpenAI || compositePoolAttemptPolicyApplies(c, apiKey) {
		groupFailover.Close()
		return groupFailover
	}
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
	s.writer.finish(s.returned)
}

// A submitted timeout can be followed by either another account in this
// group or a new group. Count it once, only for an eligible replay.
func (r *openAIGroupRecovery) classifyChat(c *gin.Context, s *chatGroupForwardStage, result *service.OpenAIForwardResult, err error) error {
	if result != nil {
		result.HeaderTimeoutRetries += r.headerTimeouts + service.APIKeyGroupFailoverFromContext(c.Request.Context()).HeaderTimeoutRetries()
	}
	err = r.classify(c, s.writer, result, err)
	var failure *service.UpstreamFailoverError
	if r.pending != nil && errors.As(err, &failure) && failure.HeaderTimeoutSubmitted {
		r.headerTimeouts++
	}
	return err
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
