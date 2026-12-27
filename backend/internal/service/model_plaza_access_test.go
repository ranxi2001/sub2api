//go:build unit

package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestPlazaModelAPIsFollowGatewayAdmission(t *testing.T) {
	image := func(platform string) Group { return Group{Platform: platform, AllowImageGeneration: true} }
	h3 := Group{Platform: PlatformMiniMax, VideoModelPrices: map[string]map[string]float64{MiniMaxH3PriceFamily: {MiniMaxH3PerSecond: 0.07}}}
	for _, tc := range []struct {
		name     string
		group    Group
		platform string
		model    string
		kind     string
		billing  BillingMode
		want     []string
	}{
		{"openai", Group{Platform: PlatformOpenAI}, "", "gpt-5.2", "", "", []string{"responses", "chat", "gemini"}},
		{"openai with messages", Group{Platform: PlatformOpenAI, AllowMessagesDispatch: true}, "", "gpt-5.2", "chat", "", []string{"responses", "chat", "messages", "gemini"}},
		{"anthropic", Group{Platform: PlatformAnthropic}, "", "claude-opus-5-5", "", "", []string{"messages", "chat", "responses", "gemini"}},
		{"gemini", Group{Platform: PlatformGemini}, "", "gemini-3-pro", "", "", []string{"gemini", "chat", "responses", "messages"}},
		{"multi-protocol provider", Group{Platform: PlatformDeepseek}, "", "deepseek-v4", "", "", []string{"chat", "responses", "messages", "gemini"}},
		{"grok", Group{Platform: PlatformGrok}, "", "grok-5", "", "", []string{"chat", "responses", "messages", "gemini"}},
		{"claude code only", Group{Platform: PlatformAnthropic, ClaudeCodeOnly: true}, "", "claude-opus-5-5", "", "", []string{"messages"}},
		{"claude code with a fallback group", Group{Platform: PlatformAnthropic, ClaudeCodeOnly: true, FallbackGroupID: new(int64(9))}, "", "claude-opus-5-5", "", "", []string{"messages", "chat", "responses", "gemini"}},
		{"codex only", Group{Platform: PlatformOpenAI, CodexCLIOnly: true, AllowMessagesDispatch: true}, "", "gpt-5.2", "", "", []string{"responses"}},
		{"composite openai", Group{Platform: PlatformComposite}, PlatformOpenAI, "gpt-5.2", "", "", []string{"responses", "chat"}},
		{"composite claude", Group{Platform: PlatformComposite}, PlatformAnthropic, "claude-opus-5-5", "", "", []string{"messages", "chat", "responses"}},
		{"composite gemini", Group{Platform: PlatformComposite}, PlatformGemini, "gemini-3-pro", "", "", []string{"gemini", "chat", "responses", "messages"}},
		{"images", image(PlatformOpenAI), "", "gpt-image-2", "", "", []string{"images", "image_edits", "gemini"}},
		{"images disabled", Group{Platform: PlatformOpenAI}, "", "gpt-image-2", "", "", nil},
		{"gemini images", image(PlatformGemini), "", "gemini-3-pro-image", "", "", []string{"gemini", "images", "image_edits"}},
		{"gemini images over openai", image(PlatformOpenAI), "", "gemini-3-pro-image", "", "", []string{"images", "image_edits", "gemini"}},
		{"images in composite", image(PlatformComposite), PlatformOpenAI, "gpt-image-2", "", "", []string{"images", "image_edits"}},
		{"gemini images in composite", image(PlatformComposite), PlatformGemini, "gemini-3-pro-image", "", "", []string{"gemini", "images", "image_edits"}},
		{"closed formats", Group{Platform: PlatformGemini, APIFormats: []string{APIProtocolChatCompletions, APIProtocolResponses}}, "", "gemini-3-pro", "", "", []string{"chat", "responses"}},
		{"only the Images format", Group{Platform: PlatformGemini, AllowImageGeneration: true, APIFormats: []string{APIFormatOpenAIImages}}, "", "gemini-3-pro-image", "", "", []string{"images", "image_edits"}},
		{"formats do not cover embeddings", Group{Platform: PlatformOpenAI, APIFormats: []string{APIProtocolResponses}}, "", "text-embedding-3-small", "", "", []string{"embeddings"}},
		{"gemini images disabled", Group{Platform: PlatformGemini}, "", "gemini-3-pro-image", "", "", nil},
		{"grok video", image(PlatformGrok), "", "grok-imagine-video", "", "", []string{"videos"}},
		{"video billing", image(PlatformOpenAI), "", "sora-2", "", BillingModeVideo, []string{"videos"}},
		{"video disabled", Group{Platform: PlatformQwen}, "", "wan2.6-t2v", "", BillingModeVideo, nil},
		{"qwen video", image(PlatformQwen), "", "wan3.0-video", "", BillingModeVideo, []string{"videos"}},
		{"qwen video in composite", image(PlatformComposite), PlatformQwen, "wan3.0-video", "", BillingModeVideo, nil},
		{"minimax h3 needs a tariff, not the image switch", h3, "", "MiniMax-H3", "", "", []string{"videos"}},
		{"minimax h3 without a tariff", image(PlatformMiniMax), "", "MiniMax-H3", "", "", nil},
		{"seedance", image(PlatformOpenAI), "", "doubao-seedance-2-0", "", "", []string{"seedance"}},
		{"embedding", Group{Platform: PlatformOpenAI}, "", "text-embedding-3-small", "", "", []string{"embeddings"}},
		{"embedding elsewhere", Group{Platform: PlatformGemini}, "", "gemini-embedding-001", "embedding", "", nil},
		{"typesafe", Group{Platform: PlatformTypeSafe}, "", "system-one", "", "", []string{"systemone"}},
		{"speech", Group{Platform: PlatformOpenAI}, "", "gpt-4o-mini-tts", "audio_speech", "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.platform == "" {
				tc.platform = tc.group.Platform
			}
			m := PlazaModel{Platform: tc.platform, Name: tc.model}
			if tc.billing != "" {
				m.Pricing = &ChannelModelPricing{BillingMode: tc.billing}
			}
			require.Equal(t, tc.want, plazaModelAPIs(&tc.group, &m, ModelFacts{kind: tc.kind}))
		})
	}
}

func TestPlazaGroupClient(t *testing.T) {
	fallback := int64(9)
	require.Empty(t, plazaGroupClient(&Group{}))
	require.Equal(t, PlazaClientCodex, plazaGroupClient(&Group{CodexCLIOnly: true}))
	require.Equal(t, PlazaClientClaudeCode, plazaGroupClient(&Group{ClaudeCodeOnly: true}))
	require.Empty(t, plazaGroupClient(&Group{ClaudeCodeOnly: true, FallbackGroupID: &fallback}))
}

func TestPlazaV2CarriesAccessAndFactsOfPublicNamesOnly(t *testing.T) {
	account := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true,
		Credentials: map[string]any{"model_mapping": map[string]any{"house-model": "gpt-5.2"}}}
	svc := newPlazaService([]Channel{plazaPricedChannel(1, "c", []int64{10}, PlatformOpenAI, "house-model")},
		[]Group{{ID: 10, Platform: PlatformOpenAI, Status: StatusActive, StreamOnly: true, CodexCLIOnly: true}}, factsPricingService(t, "", ""))
	svc.gatewayService = &GatewayService{accountRepo: &modelsListAccountRepoStub{byGroup: map[int64][]Account{10: {account}}}}
	groups, err := svc.ListGroupsForMode(t.Context(), ModelPlazaModeV2)
	require.NoError(t, err)
	require.Len(t, groups, 1)
	require.True(t, groups[0].StreamOnly)
	require.Equal(t, PlazaClientCodex, groups[0].Client)
	require.Len(t, groups[0].Models, 1)
	require.Equal(t, "house-model", groups[0].Models[0].Name)
	require.Equal(t, []string{"responses"}, groups[0].Models[0].APIs)

	facts, source := svc.VisibleFacts([]string{"house-model"}, true)
	require.Empty(t, facts, "the mapped upstream model must stay private")
	require.Nil(t, source)
	facts, source = svc.VisibleFacts([]string{"gpt-5.2", "gpt-5.2"}, true)
	require.NotEmpty(t, facts["gpt-5.2"].Scores)
	require.Equal(t, "Artificial Analysis", source.Name)
	facts, source = svc.VisibleFacts([]string{"gpt-5.2"}, false)
	require.Empty(t, facts["gpt-5.2"].Scores)
	require.NotZero(t, facts["gpt-5.2"].ContextTokens)
	require.Nil(t, source)
}
