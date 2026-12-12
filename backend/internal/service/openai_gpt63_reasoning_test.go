//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/Wei-Shaw/sub2api/internal/pkg/openai"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

// A catalog addition must not advertise an effort that forwarding downgrades.
func TestDefaultOpenAIModelEffortsMatchForwarding(t *testing.T) {
	for _, model := range openai.DefaultModels {
		for _, effort := range model.ReasoningEfforts {
			t.Run(model.ID+"/"+effort, func(t *testing.T) {
				require.Equal(t, effort, normalizeOpenAIReasoningEffortForModel(effort, model.ID))
			})
		}
	}
}

func TestGPT63ReasoningIdentityAndConversions(t *testing.T) {
	const base = "gpt-6.3-astra"
	require.Contains(t, openai.DefaultModelIDs(), base)
	for _, suffix := range []string{"", "-low", "-medium", "-high", "-xhigh", "-max", "-openai-compact", "-2026-12-11"} {
		model := "openai/" + strings.ToUpper(base+suffix)
		require.Equal(t, base, normalizeCodexModel(model))
		if suffix == "-2026-12-11" {
			require.Equal(t, base+suffix, NormalizeOpenAICompatRequestedModel(model))
		} else {
			require.Equal(t, base, NormalizeOpenAICompatRequestedModel(model))
		}
		require.Equal(t, base, normalizeGPT63PricingModel(model))
		require.Equal(t, "max", normalizeOpenAIReasoningEffortForModel(" MAX ", model))
	}
	for _, effort := range []string{"low", "medium", "high", "xhigh", "max"} {
		t.Run(effort, func(t *testing.T) {
			req := &apicompat.AnthropicRequest{Model: base + "-" + effort}
			applyOpenAICompatModelNormalization(req)
			converted, err := apicompat.AnthropicToResponses(req)
			require.NoError(t, err)
			require.Equal(t, base, converted.Model)
			require.Equal(t, effort, converted.Reasoning.Effort)
			chat, err := apicompat.ChatCompletionsToResponses(&apicompat.ChatCompletionsRequest{Model: base, ReasoningEffort: effort})
			require.NoError(t, err)
			require.Equal(t, effort, chat.Reasoning.Effort)
			require.NoError(t, validateGPT61CompatRequest([]byte(`{"reasoning":{"effort":"`+effort+`"}}`), base))
		})
	}
	// Date aliases identify the model, not an effort to inject into the request.
	dated := &apicompat.AnthropicRequest{Model: base + "-2026-12-11"}
	applyOpenAICompatModelNormalization(dated)
	require.Nil(t, dated.OutputConfig)
	for _, effort := range []string{"none", "minimal"} {
		for _, body := range []string{`{"reasoning":{"effort":"` + effort + `"}}`, `{"reasoning_effort":"` + effort + `"}`, `{"output_config":{"effort":"` + effort + `"}}`, `{"model":"` + base + "-" + effort + `"}`} {
			require.ErrorContains(t, validateGPT61CompatRequest([]byte(body), base), "does not support reasoning effort")
		}
		_, err := apicompat.ChatCompletionsToResponses(&apicompat.ChatCompletionsRequest{Model: base, ReasoningEffort: effort})
		require.Error(t, err)
	}
	for _, model := range []string{"gpt-6.3-sol", "gpt-6.3-astra-pro", "gpt-6.3-astra-preview", "gpt-6.3-astral", "gpt-6.30-astra"} {
		require.Empty(t, openai.GPT63ModelID(model))
		require.Empty(t, normalizeKnownOpenAICodexModel(model))
		require.Equal(t, "max", normalizeOpenAIReasoningEffortForModel("max", model))
	}
}

func TestGPT63CodexCatalogAndExplicitPolicy(t *testing.T) {
	const model = "gpt-6.3-astra"
	descriptor := newConfiguredCodexModelDescriptor(model)
	var levels []string
	for _, level := range descriptor.SupportedReasoningLevels {
		levels = append(levels, level.Effort)
	}
	require.Equal(t, []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent"}, levels)
	require.Equal(t, "low", *descriptor.DefaultReasoningLevel)
	require.True(t, configuredCodexSupportsPriorityServiceTier(model))
	require.False(t, openAIModelSupportsUltrafast(model))
	require.NotNil(t, descriptor.MultiAgentReasoningEffort)
	require.Equal(t, "xhigh", *descriptor.MultiAgentReasoningEffort)
	for _, tier := range descriptor.ServiceTiers {
		require.NotEqual(t, "ultrafast", tier.ID)
	}
	body := []byte(`{"model":"gpt-6.3-astra","reasoning":{"effort":"max"}}`)
	limited, changed, err := ApplyOpenAIReasoningEffortPolicy(body, "high", nil, ReasoningEffortOverLimitDowngrade, model)
	require.NoError(t, err)
	require.True(t, changed)
	require.Equal(t, "high", gjson.GetBytes(limited, "reasoning.effort").String())
	_, _, err = ApplyOpenAIReasoningEffortPolicy(body, "high", nil, ReasoningEffortOverLimitDeny, model)
	require.True(t, IsReasoningEffortPolicyDenied(err))
}

func TestGPT63MappedResponsesToChatPreservesMax(t *testing.T) {
	account := passthroughArgsFallbackAccount()
	account.Credentials["model_mapping"] = map[string]any{"public": "gpt-6.3-astra"}
	body := []byte(`{"model":"public","input":"hi","temperature":0.3,"top_p":0.8,"reasoning":{"effort":"max"}}`)
	captured := &httpUpstreamRecorder{err: errors.New("capture outbound request")}
	svc := &OpenAIGatewayService{cfg: passthroughArgsTestConfig(), httpUpstream: captured}
	_, err := svc.forwardResponsesViaRawChatCompletions(context.Background(), adaptiveProtocolTestContext("/v1/responses", body), account, body, time.Now())
	require.Error(t, err)
	var outbound map[string]any
	require.NoError(t, json.Unmarshal(captured.lastBody, &outbound))
	require.Equal(t, "gpt-6.3-astra", outbound["model"])
	require.Equal(t, "max", outbound["reasoning_effort"])
	require.NotContains(t, outbound, "temperature")
	require.NotContains(t, outbound, "top_p")
}

func TestGPT63WebSocketUsagePreservesMaxAfterMapping(t *testing.T) {
	body := []byte(`{"type":"response.create","model":"public","reasoning":{"effort":"max"}}`)
	meta := newOpenAIWSPassthroughUsageMeta("public", body)
	meta.initFromFirstFrame(body, "gpt-6.3-astra")
	meta.captureRequestedReasoningEffort(body, "public")
	require.Equal(t, "max", *meta.reasoningEffort.Load())
	require.Equal(t, "max", *meta.requestedReasoningEffort.Load())
	meta.updateFromResponseCreate(body, "gpt-6.3-astra", "public")
	require.Equal(t, "max", *meta.reasoningEffort.Load())
}
