package service

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/pkg/openai_compat"
)

// A request-local marker keeps model-specific upstream routing ahead of the
// provider's general model/adaptive rules, without modifying shared accounts.
const openAIModelProtocolOverrideKey = "_request_upstream_model_protocol"

// openAIAccountForRequest binds the account to its upstream route, or else to
// the per-model protocol of its pool. selected keeps a route that an outer
// gateway already matched when admission reloaded the account.
func openAIAccountForRequest(ctx context.Context, latest, selected *Account, inbound, model string) *Account {
	if selected != nil && selected.upstreamRoute != nil && latest != nil && latest.upstreamRoute == nil {
		return latest.bindUpstreamRoute(*selected.upstreamRoute)
	}
	if view := latest.withUpstreamRoute(ctx, inbound, model, false); view != nil && view.upstreamRoute != nil {
		return view
	}
	return openAIAccountForModelProtocol(latest, model)
}

// openAIAccountForResponsesWS is the view for Responses WebSocket clients,
// which need an upstream that speaks Responses itself.
func openAIAccountForResponsesWS(account *Account, model string) *Account {
	return openAIAccountForRequest(context.Background(), account, nil, APIProtocolResponses, model)
}

func openAIAccountForModelProtocol(account *Account, model string) *Account {
	if account == nil || account.Platform != PlatformOpenAI || account.Type != AccountTypeAPIKey {
		return account
	}
	view := *account
	protocol := upstreamRouteProtocol(&view, model)
	var mode openai_compat.ResponsesSupportMode
	switch protocol {
	case "responses":
		mode = openai_compat.ResponsesSupportModeForceResponses
	case "chat_completions":
		mode = openai_compat.ResponsesSupportModeForceChatCompletions
	default:
		return account
	}
	if account.upstreamModelProtocolSource != nil {
		view.upstreamModelProtocolSource = account.upstreamModelProtocolSource
	} else {
		view.upstreamModelProtocolSource = account
	}
	view.Extra = make(map[string]any, len(account.Extra)+2)
	for k, v := range account.Extra {
		view.Extra[k] = v
	}
	view.Extra[openai_compat.ExtraKeyResponsesMode] = string(mode)
	view.Extra[openAIModelProtocolOverrideKey] = protocol
	return &view
}

func openAIModelProtocolOverride(account *Account) string {
	if protocol := account.routedProtocol(); protocol != "" {
		return protocol
	}
	if account == nil || account.upstreamModelProtocolSource == nil {
		return ""
	}
	value, _ := account.Extra[openAIModelProtocolOverrideKey].(string)
	if value == "responses" || value == "chat_completions" {
		return value
	}
	return ""
}

// Evaluate mapping on a local copy: Account mapping caches are mutable.
func upstreamProtocolForAccountSnapshot(account *Account, model string) string {
	if account == nil {
		return "inherit"
	}
	view := *account
	return upstreamRouteProtocol(&view, model)
}

// speaksResponses reports whether an override keeps the Responses protocol.
func speaksResponses(override string) bool {
	return override == "" || override == APIProtocolResponses
}
