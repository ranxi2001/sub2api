package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/tlsfingerprint"
	"github.com/gin-gonic/gin"
)

// forwardForGateway forwards a request of a Gemini or Anthropic account whose
// upstream speaks another protocol, and reports usage the way those gateways
// bill it.
func (s *OpenAIGatewayService) forwardForGateway(ctx context.Context, c *gin.Context, account *Account, body []byte, inbound string) (*ForwardResult, error) {
	if s == nil {
		return nil, errors.New("upstream protocol bridge is not configured")
	}
	var result *OpenAIForwardResult
	var err error
	switch inbound {
	case APIProtocolChatCompletions:
		result, err = s.ForwardAsChatCompletions(ctx, c, account, body, "", "")
	case APIProtocolAnthropic:
		result, err = s.ForwardAsAnthropic(ctx, c, account, body, "", "")
	case APIProtocolResponses:
		result, err = s.Forward(ctx, c, account, body)
	default:
		return nil, fmt.Errorf("unsupported bridge inbound protocol %q", inbound)
	}
	adapted := AdaptOpenAIForwardResult(result)
	if adapted != nil {
		// OpenAI reports total prompt tokens; Gemini/Claude billing expects only
		// uncached input alongside the separate cache counters.
		adapted.Usage.InputTokens = max(0, result.Usage.InputTokens-result.Usage.CacheReadInputTokens-result.Usage.CacheCreationInputTokens)
		adapted.Usage.CacheCreation5mTokens = result.Usage.CacheCreation5mTokens
		adapted.Usage.CacheCreation1hTokens = result.Usage.CacheCreation1hTokens
		adapted.UsageUnavailable = result.UsageUnavailable || result.SLAExcluded
	}
	return adapted, err
}

func (s *GatewayService) forwardAnthropicCompatible(ctx context.Context, c *gin.Context, account *Account, body []byte, inbound string) (*ForwardResult, error) {
	if err := account.ValidateInitialProxy(); err != nil {
		return nil, err
	}
	return s.upstreamBridge.forwardForGateway(ctx, c, account, body, inbound)
}

// doAnthropicUpstream sends a Messages request along the account's route.
func (s *GatewayService) doAnthropicUpstream(req *http.Request, proxyURL string, account *Account, profile *tlsfingerprint.Profile) (*http.Response, error) {
	return sendUpstreamRoute(account, req, s.cfg, s.validateUpstreamBaseURL, func(routed *http.Request) (*http.Response, error) {
		return s.httpUpstream.DoWithTLS(routed, proxyURL, account.ID, account.Concurrency, profile)
	})
}
