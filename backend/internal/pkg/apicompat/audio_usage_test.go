package apicompat

import "testing"

func TestAudioUsageChatResponsesRoundTrip(t *testing.T) {
	chat := &ChatUsage{PromptTokens: 100, CompletionTokens: 20, PromptTokensDetails: &ChatTokenDetails{CachedTokens: 30, AudioTokens: 50, CachedTokensDetails: &CachedTokensDetails{AudioTokens: 10}}, CompletionTokensDetails: &ChatTokenDetails{AudioTokens: 8}}
	responses := ChatUsageToResponsesUsage(chat)
	if responses.InputTokensDetails == nil || responses.InputTokensDetails.AudioTokens != 50 || responses.InputTokensDetails.CachedTokensDetails == nil || responses.InputTokensDetails.CachedTokensDetails.AudioTokens != 10 || responses.OutputTokensDetails == nil || responses.OutputTokensDetails.AudioTokens != 8 {
		t.Fatalf("lost detail: %+v", responses)
	}
	back := chatUsageFromResponsesUsage(responses)
	if back.PromptTokensDetails == nil || back.PromptTokensDetails.AudioTokens != 50 || back.PromptTokensDetails.CachedTokensDetails == nil || back.PromptTokensDetails.CachedTokensDetails.AudioTokens != 10 || back.CompletionTokensDetails.AudioTokens != 8 {
		t.Fatalf("lost round-trip: %+v", back)
	}
}

func TestImageUsageChatResponsesRoundTrip(t *testing.T) {
	chat := &ChatUsage{PromptTokens: 100, CompletionTokens: 20, PromptTokensDetails: &ChatTokenDetails{CachedTokens: 30, ImageTokens: 60, CachedTokensDetails: &CachedTokensDetails{ImageTokens: 20}}, CompletionTokensDetails: &ChatTokenDetails{ImageTokens: 8}}
	resp := ChatUsageToResponsesUsage(chat)
	if resp.InputTokensDetails == nil || resp.InputTokensDetails.ImageTokens != 60 || resp.InputTokensDetails.CachedTokensDetails == nil || resp.InputTokensDetails.CachedTokensDetails.ImageTokens != 20 || resp.OutputTokensDetails.ImageTokens != 8 {
		t.Fatalf("lost image detail: %+v", resp)
	}
	back := chatUsageFromResponsesUsage(resp)
	if back.PromptTokensDetails == nil || back.PromptTokensDetails.ImageTokens != 60 || back.PromptTokensDetails.CachedTokensDetails.ImageTokens != 20 || back.CompletionTokensDetails.ImageTokens != 8 {
		t.Fatalf("lost image round-trip: %+v", back)
	}
}
