package service

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"

	"github.com/Wei-Shaw/sub2api/internal/pkg/claude"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
)

type accountTestRouteKey struct{}

type accountTestRoute struct {
	account     *Account
	cfg         *config.Config
	validateURL func(string) (string, error)
}

// sendAccountTestRoute gives test requests the address and credential of the
// account's route, the same as real traffic.
func sendAccountTestRoute(req *http.Request, send func(*http.Request) (*http.Response, error)) (*http.Response, error) {
	route, ok := req.Context().Value(accountTestRouteKey{}).(accountTestRoute)
	if !ok {
		return send(req)
	}
	return sendUpstreamRoute(route.account, req, route.cfg, route.validateURL, send)
}

// accountForTest binds the account to the route that a client of its own
// platform would hit with the model. It returns nil without such a route.
func accountForTest(ctx context.Context, account *Account, modelID string) (view *Account, model, inbound string) {
	if account == nil || !platformAcceptsUpstreamRoutes(account.Platform, account.Type) {
		return nil, "", ""
	}
	model = strings.TrimSpace(modelID)
	switch account.Platform {
	case PlatformAnthropic:
		inbound, model = APIProtocolAnthropic, firstNonEmptyString(model, claude.DefaultTestModel)
	case PlatformGemini:
		inbound, model = APIProtocolGemini, firstNonEmptyString(model, geminiDefaultTestModel(account))
	default:
		inbound, model = APIProtocolResponses, firstNonEmptyString(model, openai.DefaultTestModel)
	}
	mapping := *account // Mapping caches are mutable.
	mapped := mapping.GetMappedModel(model)
	image := isOpenAIImageGenerationModel(mapped) || isGeminiImageOutputModel(mapped) || mapping.AllowsExtraImageModel(model)
	if image && account.Platform == PlatformOpenAI {
		inbound = APIFormatOpenAIImages
	}
	view = account.withUpstreamRoute(ctx, inbound, model, image)
	if view.upstreamRoute == nil {
		return nil, "", ""
	}
	return view, model, inbound
}

func (s *AccountTestService) testRoutedAccountConnection(c *gin.Context, view *Account, model, inbound, prompt string) error {
	target := view.upstreamRoute.To
	recordQualityBatchRoute(c, view, model, view.Platform+":route:"+target)
	c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), accountTestRouteKey{},
		accountTestRoute{account: view, cfg: s.cfg, validateURL: s.validateUpstreamBaseURL}))
	s.sendEvent(c, TestEvent{Type: "status", Text: fmt.Sprintf("Upstream route: %s -> %s", inbound, target)})
	switch target {
	case APIProtocolGemini:
		return s.testGeminiAccountConnection(c, view, model, prompt)
	case APIProtocolAnthropic:
		if view.Platform == PlatformAnthropic {
			return s.testClaudeAccountConnection(c, view, model)
		}
		return s.testCNProviderAnthropicConnection(c, view, model)
	case APIProtocolChatCompletions:
		return s.testCNProviderChatCompletionsConnection(c, view, model, prompt)
	case APIFormatOpenAIImages:
		// The Images tester reads the credentials of an OpenAI account.
		images := *view
		images.Platform = PlatformOpenAI
		return s.testOpenAIImageAPIKey(c, c.Request.Context(), &images, images.GetMappedModel(model), firstNonEmptyString(strings.TrimSpace(prompt), defaultOpenAIImageTestPrompt))
	default:
		return s.testOpenAIAccountConnection(c, view, model, prompt, AccountTestModeDefault)
	}
}
