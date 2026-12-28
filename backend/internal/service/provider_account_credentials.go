package service

import (
	"maps"
	"slices"

	"github.com/Wei-Shaw/sub2api/internal/domain"
)

// ProviderAccountCredentials builds the same platform-specific credentials as
// the account manager's API-key form, using one address for the relay.
func ProviderAccountCredentials(root, siteType, platform, key string) (string, map[string]any, error) {
	credentials := map[string]any{"base_url": root, "api_key": key}
	if platform == PlatformGateway {
		switch siteType {
		case ProviderSiteSub2API:
			credentials[GatewayUpstreamKindCredentialKey] = "sub2api"
		case ProviderSiteNewAPI:
			credentials[GatewayUpstreamKindCredentialKey] = "new_api"
		default:
			return "", nil, ErrGatewayAccountIdentity
		}
		credentials["model_mapping"] = map[string]any{}
		return AccountTypeGateway, credentials, nil
	}
	if !domain.IsConcretePlatform(platform) {
		return "", nil, ErrMatureProviderValidation
	}
	switch platform {
	case PlatformGrok:
		credentials["base_url"] = root + "/v1"
	case PlatformGemini:
		credentials["api_protocol"] = APIProtocolGemini
		if root == "https://generativelanguage.googleapis.com" {
			credentials["tier_id"] = GeminiTierAIStudioFree
		}
	case PlatformTypeSafe:
		credentials["model_mapping"] = map[string]any{"jev-latest": "jev-latest"}
	case PlatformAntigravity:
		mapping := make(map[string]any, len(domain.DefaultAntigravityModelMapping))
		for model, upstream := range domain.DefaultAntigravityModelMapping {
			mapping[model] = upstream
		}
		credentials["model_mapping"] = mapping
	case PlatformOllamaCloud:
		// The account manager starts with this priced model whitelist, which
		// also satisfies the backend pricing gate for newly created accounts.
		models := DefaultOllamaCloudModelIDs()
		mapping := make(map[string]any, len(models))
		for _, model := range models {
			mapping[model] = model
		}
		credentials["model_mapping"] = mapping
	}
	if profile := LookupProviderProfile(platform); profile != nil {
		applyProviderAccountAdaptiveCredentials(credentials, root, profile)
	}
	return AccountTypeAPIKey, credentials, nil
}

func applyProviderAccountAdaptiveCredentials(credentials map[string]any, root string, profile *ProviderProfile) {
	mode := profile.DefaultMode
	if profile.Platform == PlatformOpenCodeGo {
		// The account manager defaults a new OpenCode account to Zen. A
		// recognizable Go endpoint still selects the matching Go profile.
		mode = AccountModeZen
	}
	endpoints := profile.Endpoints(mode)
	official := providerAccountOfficialRoot(root, endpoints)
	if !official {
		for _, candidate := range slices.Sorted(maps.Keys(profile.Modes)) {
			if alternate := profile.Endpoints(candidate); providerAccountOfficialRoot(root, alternate) {
				mode, endpoints, official = candidate, alternate, true
				break
			}
		}
	}
	bases := make(map[string]any, len(endpoints.BaseURLs))
	for protocol, endpoint := range endpoints.BaseURLs {
		switch {
		case official:
			bases[protocol] = endpoint
		case protocol == APIProtocolAnthropic:
			bases[protocol] = root
		default:
			bases[protocol] = root + "/v1"
		}
	}
	credentials["account_mode"] = mode
	credentials["api_protocol"] = APIProtocolAdaptive
	credentials["api_base_urls"] = bases
	if base := bases[APIProtocolChatCompletions]; base != nil {
		credentials["base_url"] = base
	}
	if len(endpoints.ProtocolRules) > 0 {
		rules := make([]any, 0, len(endpoints.ProtocolRules))
		for _, rule := range endpoints.ProtocolRules {
			entry := map[string]any{"pattern": rule.Pattern, "protocol": rule.Protocol}
			if len(rule.Protocols) > 1 {
				entry["protocols"] = slices.Clone(rule.Protocols)
			}
			rules = append(rules, entry)
		}
		credentials[protocolRulesCredentialKey] = rules
	}
}

func providerAccountOfficialRoot(root string, endpoints ProviderEndpoints) bool {
	for _, baseURL := range endpoints.BaseURLs {
		if official, err := ProviderSiteRoot(baseURL); err == nil && official == root {
			return true
		}
	}
	return false
}
