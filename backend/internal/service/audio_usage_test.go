package service

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/apicompat"
	"github.com/tidwall/gjson"
	"testing"
)

func TestAudioUsageParsingAndBillingProjection(t *testing.T) {
	cases := []struct{ name, usage string }{
		{"responses", `{"input_tokens":100,"output_tokens":30,"input_tokens_details":{"cached_tokens":40,"audio_tokens":50,"image_tokens":10,"cached_tokens_details":{"audio_tokens":20}},"output_tokens_details":{"audio_tokens":12,"image_tokens":3}}`},
		{"chat", `{"prompt_tokens":100,"completion_tokens":30,"prompt_tokens_details":{"cached_tokens":40,"audio_tokens":50,"image_tokens":10,"cached_tokens_details":{"audio_tokens":20}},"completion_tokens_details":{"audio_tokens":12,"image_tokens":3}}`},
		{"realtime", `{"input_tokens":100,"output_tokens":30,"input_token_details":{"audio_tokens":50,"cached_tokens":40,"cached_tokens_details":{"audio_tokens":20}},"input_tokens_details":{"image_tokens":10},"output_token_details":{"audio_tokens":12},"output_tokens_details":{"image_tokens":3}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			usage, ok := openAIUsageFromGJSON(gjson.Parse(tc.usage))
			if !ok {
				t.Fatal("no usage")
			}
			if usage.AudioInputTokens != 50 || usage.AudioCacheReadTokens != 20 || usage.AudioOutputTokens != 12 || usage.ImageInputTokens != 10 || usage.ImageOutputTokens != 3 {
				t.Fatalf("bad detail: %+v", usage)
			}
			tokens := usage.billingUsageTokens()
			if tokens.InputTokens != 60 || tokens.AudioInputTokens != 30 || tokens.AudioCacheReadTokens != 20 || tokens.OutputTokens != 30 || tokens.AudioOutputTokens != 12 || tokens.ImageInputTokens != 10 || tokens.ImageOutputTokens != 3 {
				t.Fatalf("bad projection: %+v", tokens)
			}
		})
	}
}

func TestAudioUsageUnknownAndPartialStream(t *testing.T) {
	u, ok := openAIUsageFromGJSON(gjson.Parse(`{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":25,"audio_tokens":30}}`))
	if !ok {
		t.Fatal("missing")
	}
	if u.AudioCacheReadTokens != 0 {
		t.Fatal("inferred audio cache")
	}
	if u.billingUsageTokens().AudioInputTokens != 0 {
		t.Fatal("unknown cached audio must not be guessed as uncached")
	}
	var stream OpenAIUsage
	parseOpenAIWSResponseUsageFromCompletedEvent([]byte(`{"type":"response.in_progress","response":{"usage":{"input_tokens":100,"input_tokens_details":{"audio_tokens":30,"cached_tokens":25,"cached_tokens_details":{"audio_tokens":10}}}}}`), &stream)
	parseOpenAIWSResponseUsageFromCompletedEvent([]byte(`{"type":"response.completed","response":{"usage":{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"cached_tokens":25},"output_tokens_details":{"audio_tokens":5}}}}`), &stream)
	if stream.AudioInputTokens != 30 || stream.AudioCacheReadTokens != 10 || stream.AudioOutputTokens != 5 {
		t.Fatalf("partial details lost: %+v", stream)
	}
	bad, _ := openAIUsageFromGJSON(gjson.Parse(`{"input_tokens":10,"output_tokens":5,"input_tokens_details":{"audio_tokens":-2,"cached_tokens":2,"cached_tokens_details":{"audio_tokens":2.5}},"output_tokens_details":{"audio_tokens":"4"}}`))
	if bad.AudioInputTokens != 0 || bad.AudioCacheReadTokens != 0 || bad.AudioOutputTokens != 0 {
		t.Fatalf("invalid audio accepted: %+v", bad)
	}
}

func TestAudioUsageTypedResponsesConversion(t *testing.T) {
	typed := &apicompat.ResponsesUsage{InputTokens: 100, OutputTokens: 30, InputTokensDetails: &apicompat.ResponsesInputTokensDetails{CachedTokens: 20, AudioTokens: 40, CachedTokensDetails: &apicompat.CachedTokensDetails{AudioTokens: 10}}, OutputTokensDetails: &apicompat.ResponsesOutputTokensDetails{AudioTokens: 12}}
	usage := copyOpenAIUsageFromResponsesUsage(typed)
	if usage.AudioInputTokens != 40 || usage.AudioCacheReadTokens != 10 || usage.AudioOutputTokens != 12 {
		t.Fatalf("typed details lost: %+v", usage)
	}
	tokens := usage.billingUsageTokens()
	if tokens.AudioInputTokens != 30 || tokens.AudioCacheReadTokens != 10 || tokens.AudioOutputTokens != 12 {
		t.Fatalf("bad typed projection: %+v", tokens)
	}
}

func TestAudioUsageGeminiModalityDetails(t *testing.T) {
	body := []byte(`{"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":30,"candidatesTokenCount":20,"thoughtsTokenCount":5,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":50}],"cacheTokensDetails":[{"modality":"AUDIO","tokenCount":12}],"candidatesTokensDetails":[{"modality":"AUDIO","tokenCount":8},{"modality":"IMAGE","tokenCount":3}]}}`)
	u := extractGeminiUsage(body)
	if u == nil {
		t.Fatal("missing usage")
	}
	if u.InputTokens != 70 || u.AudioInputTokens != 38 || u.AudioCacheReadTokens != 12 || u.OutputTokens != 25 || u.AudioOutputTokens != 8 || u.ImageOutputTokens != 3 {
		t.Fatalf("bad Gemini usage: %+v", u)
	}
	tokens := u.billingUsageTokens()
	if tokens.AudioInputTokens != 38 || tokens.AudioCacheReadTokens != 12 || tokens.AudioOutputTokens != 8 {
		t.Fatalf("bad Gemini projection: %+v", tokens)
	}
	unknown := extractGeminiUsage([]byte(`{"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":30,"promptTokensDetails":[{"modality":"AUDIO","tokenCount":50}]}}`))
	if unknown == nil || unknown.AudioInputTokens != 0 || unknown.AudioCacheReadTokens != 0 {
		t.Fatalf("guessed cached modality: %+v", unknown)
	}
}

func TestImageUsageMixedDetailsAndProjection(t *testing.T) {
	for _, raw := range []string{
		`{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"image_tokens":60,"cached_tokens":30,"cached_tokens_details":{"image_tokens":20}},"output_tokens_details":{"image_tokens":8}}`,
		`{"prompt_tokens":100,"completion_tokens":20,"prompt_tokens_details":{"image_tokens":60,"cached_tokens":30,"cached_tokens_details":{"image_tokens":20}},"completion_tokens_details":{"image_tokens":8}}`,
	} {
		u, ok := openAIUsageFromGJSON(gjson.Parse(raw))
		if !ok {
			t.Fatal("missing usage")
		}
		tokens := u.billingUsageTokens()
		if tokens.InputTokens != 70 || tokens.ImageInputTokens != 40 || tokens.ImageCacheReadTokens != 20 || tokens.OutputTokens != 20 || tokens.ImageOutputTokens != 8 {
			t.Fatalf("incorrect image details: %+v", tokens)
		}
	}
	old, _ := openAIUsageFromGJSON(gjson.Parse(`{"input_tokens":100,"output_tokens":20,"input_tokens_details":{"image_tokens":60,"cached_tokens":30}}`))
	if old.billingUsageTokens().ImageInputTokens != 60 || old.billingUsageTokens().ImageCacheReadTokens != 0 {
		t.Fatal("missing modality detail changed legacy projection")
	}
}

func TestImageUsageGeminiModalityDetails(t *testing.T) {
	u := extractGeminiUsage([]byte(`{"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":30,"candidatesTokenCount":20,"promptTokensDetails":[{"modality":"IMAGE","tokenCount":60}],"cacheTokensDetails":[{"modality":"IMAGE","tokenCount":20}],"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":8}]}}`))
	if u == nil {
		t.Fatal("missing")
	}
	tokens := u.billingUsageTokens()
	if tokens.InputTokens != 70 || tokens.ImageInputTokens != 40 || tokens.ImageCacheReadTokens != 20 || tokens.ImageOutputTokens != 8 {
		t.Fatalf("bad Gemini image projection: %+v", tokens)
	}
	old := extractGeminiUsage([]byte(`{"usageMetadata":{"promptTokenCount":100,"cachedContentTokenCount":30,"candidatesTokenCount":20}}`))
	if old == nil || old.ImageInputTokens != 0 || old.ImageCacheReadTokens != 0 || old.ImageOutputTokens != 0 {
		t.Fatal("missing details altered old behavior")
	}
}

func TestAudioUsageContradictoryModalitiesDoNotExceedTotals(t *testing.T) {
	u, ok := openAIUsageFromGJSON(gjson.Parse(`{"input_tokens":100,"output_tokens":10,"input_tokens_details":{"cached_tokens":30,"image_tokens":40,"audio_tokens":50,"cached_tokens_details":{"image_tokens":25,"audio_tokens":20}},"output_tokens_details":{"image_tokens":8,"audio_tokens":7}}`))
	if !ok {
		t.Fatal("missing")
	}
	tokens := u.billingUsageTokens()
	if tokens.ImageCacheReadTokens+tokens.AudioCacheReadTokens > tokens.CacheReadTokens || tokens.ImageOutputTokens+tokens.AudioOutputTokens > tokens.OutputTokens || tokens.AudioInputTokens != 0 {
		t.Fatalf("inconsistent modalities overcounted: %+v", tokens)
	}
}
