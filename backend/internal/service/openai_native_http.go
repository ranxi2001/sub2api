package service

import (
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
	"github.com/Wei-Shaw/sub2api/internal/util/responseheaders"
)

const openAIAzureResponseHeadersKey = "openai_azure_response_headers"

func validateOpenAINativeHTTPOptions(platform, accountType string, extra map[string]any) error {
	raw, azure := extra[openAIAzureResponseHeadersKey]
	if !azure && extra[openai_compat.ExtraKeyResponsesMode] != string(openai_compat.ResponsesSupportModeFollowInbound) {
		return nil
	}
	if platform != PlatformOpenAI || accountType != AccountTypeAPIKey {
		return infraerrors.BadRequest("OPENAI_NATIVE_HTTP_ACCOUNT_INVALID", "native HTTP settings require an OpenAI API-key account")
	}
	if _, ok := raw.(bool); azure && raw != nil && !ok {
		return infraerrors.BadRequest("OPENAI_AZURE_RESPONSE_HEADERS_INVALID", "openai_azure_response_headers must be a boolean or null")
	}
	return nil
}

// Only concrete OpenAI API keys can opt in. A temporary transport view of a
// gateway, managed connection or SDK account must keep its own protocol policy.
func (a *Account) supportsOpenAINativeHTTPOptions() bool {
	return a != nil && a.IsOpenAIApiKey() && a.gatewayProtocolSource == nil &&
		!a.HasManagedOpenAIConnections() && !a.IsCopilotSDKEnabled()
}

func (a *Account) followsOpenAIInboundProtocol() bool {
	return a.supportsOpenAINativeHTTPOptions() &&
		a.Extra[openai_compat.ExtraKeyResponsesMode] == string(openai_compat.ResponsesSupportModeFollowInbound)
}

// No wildcard: subscription identifiers, session headers and cookies stay private.
var openAIAzureResponseHeaders = []string{
	"apim-request-id", "azureai-fe-offer-type", "azureai-fe-is-streaming",
	"x-ms-region", "x-ms-served-model", "x-ms-rai-invoked",
}

func compileOpenAIAzureResponseHeaderFilter(cfg *config.Config) *responseheaders.CompiledHeaderFilter {
	if cfg == nil || !cfg.Security.ResponseHeaders.Enabled {
		return nil
	}
	// Keep the global allowlist immutable. ForceRemove still wins over every addition.
	policy := cfg.Security.ResponseHeaders
	policy.AdditionalAllowed = slices.Concat(policy.AdditionalAllowed, openAIAzureResponseHeaders)
	return responseheaders.CompileHeaderFilter(policy)
}

func (s *OpenAIGatewayService) openAITextHeaderFilter(a *Account) *responseheaders.CompiledHeaderFilter {
	if s.azureResponseHeaderFilter != nil && a.supportsOpenAINativeHTTPOptions() && a.Extra[openAIAzureResponseHeadersKey] == true {
		return s.azureResponseHeaderFilter
	}
	return s.responseHeaderFilter
}
