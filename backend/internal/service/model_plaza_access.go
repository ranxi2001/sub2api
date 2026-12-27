package service

import (
	"slices"
	"strings"
)

// Client APIs a plaza visitor can call. The values are part of the plaza
// response; the page holds the path and the sample request of each one.
const (
	PlazaAPIChat       = "chat"
	PlazaAPIResponses  = "responses"
	PlazaAPIMessages   = "messages"
	PlazaAPIGemini     = "gemini"
	PlazaAPIImages     = "images"
	PlazaAPIImageEdits = "image_edits"
	PlazaAPIVideos     = "videos"
	PlazaAPISeedance   = "seedance"
	PlazaAPIEmbeddings = "embeddings"
	PlazaAPISystemOne  = "systemone"
)

// PlazaClientClaudeCode and PlazaClientCodex name the only client that a group
// serves. Sample requests from other clients are rejected there.
const (
	PlazaClientClaudeCode = "claude_code"
	PlazaClientCodex      = "codex"
)

// plazaAPIFormats maps the APIs that a group can close to its api_formats setting.
var plazaAPIFormats = map[string]string{
	PlazaAPIChat:       APIProtocolChatCompletions,
	PlazaAPIResponses:  APIProtocolResponses,
	PlazaAPIMessages:   APIProtocolAnthropic,
	PlazaAPIGemini:     APIProtocolGemini,
	PlazaAPIImages:     APIFormatOpenAIImages,
	PlazaAPIImageEdits: APIFormatOpenAIImages,
}

func plazaGroupClient(g *Group) string {
	switch {
	case g.CodexCLIOnly:
		return PlazaClientCodex
	// With a fallback group other clients are still served.
	case g.ClaudeCodeOnly && g.FallbackGroupID == nil:
		return PlazaClientClaudeCode
	default:
		return ""
	}
}

// plazaModelAPIs lists the APIs that admit this model in this group, preferred
// first. It mirrors the gateway's platform and group checks and must follow
// them: an API that is missing here only loses its sample, but one listed by
// mistake sends visitors to an error.
func plazaModelAPIs(g *Group, m *PlazaModel, facts ModelFacts) []string {
	apis := slices.DeleteFunc(plazaPlatformAPIs(g, m, facts), func(api string) bool {
		format, restricted := plazaAPIFormats[api]
		return restricted && !g.AcceptsAPIFormat(format)
	})
	client := plazaGroupClient(g)
	if client == "" {
		return apis
	}
	return slices.DeleteFunc(apis, func(api string) bool {
		if client == PlazaClientClaudeCode {
			return api != PlazaAPIMessages
		}
		// Codex talks to the Responses API.
		return api == PlazaAPIChat || api == PlazaAPIMessages || api == PlazaAPIGemini
	})
}

func plazaPlatformAPIs(g *Group, m *PlazaModel, facts ModelFacts) []string {
	platform, name := m.Platform, strings.ToLower(strings.TrimSpace(m.Name))
	composite := g.Platform == PlatformComposite
	multiProtocol := platform == PlatformGrok || IsMultiProtocolAPIKeyProvider(platform)
	billing := BillingMode("")
	if m.Pricing != nil {
		billing = m.Pricing.BillingMode
	}
	// The gateway converts between the Images API and Gemini. Composite groups
	// route the Gemini API only to accounts that speak it.
	images := []string{PlazaAPIImages, PlazaAPIImageEdits, PlazaAPIGemini}
	if composite {
		images = images[:2]
	}
	media := func(apis ...string) []string {
		if !g.AllowImageGeneration {
			return nil
		}
		return apis
	}

	switch {
	case platform == PlatformTypeSafe:
		return []string{PlazaAPISystemOne}
	case strings.Contains(name, "seedance"):
		if platform == PlatformOpenAI {
			return media(PlazaAPISeedance)
		}
		return nil
	case platform == PlatformMiniMax && strings.HasPrefix(name, MiniMaxH3PriceFamily):
		// H3 is gated by its own group tariff instead of the image switch.
		if composite || len(g.VideoModelPrices[MiniMaxH3PriceFamily]) == 0 {
			return nil
		}
		return []string{PlazaAPIVideos}
	case isGrokVideoBillingModel(name), billing == BillingModeVideo, facts.kind == "video_generation":
		if platform == PlatformGrok || platform == PlatformOpenAI || platform == PlatformQwen && !composite {
			return media(PlazaAPIVideos)
		}
		return nil
	case isGeminiCompatibleImageModel(name):
		if platform == PlatformGemini || platform == PlatformAntigravity {
			return media(PlazaAPIGemini, PlazaAPIImages, PlazaAPIImageEdits)
		}
		if platform == PlatformOpenAI {
			return media(images...)
		}
		return nil
	case isOpenAIImageGenerationModel(name):
		if platform == PlatformOpenAI || platform == PlatformGrok {
			return media(images...)
		}
		return nil
	case facts.kind == "embedding", strings.Contains(name, "embedding"):
		if platform == PlatformOpenAI {
			return []string{PlazaAPIEmbeddings}
		}
		return nil
	case facts.kind != "" && facts.kind != "chat" && facts.kind != "responses" && facts.kind != "completion":
		// Speech, transcription and reranking have no sample.
		return nil
	}

	messages := multiProtocol || platform != PlatformOpenAI || g.AllowMessagesDispatch
	gemini := platform == PlatformGemini || platform == PlatformAntigravity ||
		!composite && PlatformAcceptsGeminiInboundBridge(platform)
	order := []string{PlazaAPIChat, PlazaAPIResponses, PlazaAPIMessages, PlazaAPIGemini}
	switch platform {
	case PlatformAnthropic:
		order = []string{PlazaAPIMessages, PlazaAPIChat, PlazaAPIResponses, PlazaAPIGemini}
	case PlatformOpenAI:
		order = []string{PlazaAPIResponses, PlazaAPIChat, PlazaAPIMessages, PlazaAPIGemini}
	case PlatformGemini, PlatformAntigravity:
		order = []string{PlazaAPIGemini, PlazaAPIChat, PlazaAPIResponses, PlazaAPIMessages}
	}
	apis := make([]string, 0, len(order))
	for _, api := range order {
		if api == PlazaAPIMessages && !messages || api == PlazaAPIGemini && !gemini {
			continue
		}
		apis = append(apis, api)
	}
	return apis
}
