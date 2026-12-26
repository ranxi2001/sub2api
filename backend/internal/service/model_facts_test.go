//go:build unit

package service

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func factsPricingService(t *testing.T, fallback, downloaded string) *PricingService {
	t.Helper()
	dir := t.TempDir()
	cfg := &config.Config{}
	cfg.Pricing.DataDir = dir
	cfg.Pricing.FallbackFile = filepath.Join(dir, "fallback.json")
	s := &PricingService{cfg: cfg}
	if fallback != "" {
		require.NoError(t, os.WriteFile(cfg.Pricing.FallbackFile, []byte(fallback), 0o600))
	}
	if downloaded != "" {
		require.NoError(t, os.WriteFile(s.getPricingFilePath(), []byte(downloaded), 0o600))
	}
	return s
}

func TestBundledBenchmarksAreUsable(t *testing.T) {
	data, err := parseModelBenchmarks(modelBenchmarksJSON)
	require.NoError(t, err)
	require.Equal(t, "Artificial Analysis", data.source.Name)
	require.Equal(t, "https://artificialanalysis.ai", data.source.URL)
	require.NotEmpty(t, data.source.Version)
	require.Regexp(t, `^20\d\d-\d\d-\d\d$`, data.source.Updated)
	require.Greater(t, len(data.models), 500)
	for slug, m := range data.models {
		require.Equal(t, modelSlug(slug), slug)
		require.NotEmpty(t, m.Vendor, slug)
		require.Equal(t, pickKnown(modelModalities, m.Input), m.Input, slug)
		require.Equal(t, pickKnown(modelModalities, m.Output), m.Output, slug)
		for _, score := range m.Scores {
			require.True(t, score.Intelligence != nil || score.Coding != nil || score.Agentic != nil || score.TokensPerSecond != nil, slug)
		}
	}
}

func TestBenchmarkLookupMatchesSpellingsWithoutGuessing(t *testing.T) {
	score := func(effort string, v float64) ModelScore { return ModelScore{Effort: effort, Intelligence: &v} }
	b := modelBenchmarks{models: map[string]*benchmarkModel{
		"claude-4-5-haiku": {ID: "claude-4-5-haiku"},
		"claude-opus-5-5":  {ID: "claude-opus-5-5"},
		"gpt-5-2":          {ID: "gpt-5-2", Scores: []ModelScore{score("low", 1), score("xhigh", 2)}},
	}}
	for name, want := range map[string]string{
		"gpt-5.2": "gpt-5-2", "GPT-5.2": "gpt-5-2", "gpt-5.2-2025-12-11": "gpt-5-2", "gpt-5.2-xhigh": "gpt-5-2",
		"claude-haiku-4-5-20251001": "claude-4-5-haiku", "claude-opus-5.5": "claude-opus-5-5",
	} {
		m, _ := b.find(name)
		require.NotNil(t, m, name)
		require.Equal(t, want, m.ID, name)
	}
	// A neighbour of a known model stays unknown.
	for _, name := range []string{"gpt-5", "gpt-5.2-codex", "gpt-5.20", "claude-opus-5-6", "claude-opus-5", "my-gpt-5.2", ""} {
		m, scores := b.find(name)
		require.Nil(t, m, name)
		require.Empty(t, scores, name)
	}
	_, all := b.find("gpt-5.2")
	require.Len(t, all, 2)
	_, one := b.find("gpt-5.2-xhigh")
	require.Equal(t, []ModelScore{score("xhigh", 2)}, one)
	_, none := b.find("gpt-5.2-max")
	require.Empty(t, none)
}

func TestModelFactsReadPriceFiles(t *testing.T) {
	s := factsPricingService(t, `{
		"sample_spec": {"mode": "chat", "max_input_tokens": 1},
		"broken": {"max_input_tokens": "many"},
		"acme-chat": {"mode": "chat", "max_input_tokens": 1000, "max_output_tokens": 200},
		"acme-old": {"mode": "chat", "max_input_tokens": 5},
		"Acme-Vision": {"mode": "chat", "context_window": 9000, "max_input_tokens": 8000, "supports_vision": true, "supports_pdf_input": true,
			"supported_modalities": ["image", "text", "smell"], "supports_function_calling": true, "supports_reasoning": true, "supports_prompt_caching": true},
		"acme-image": {"mode": "image_generation", "max_output_tokens": 4096},
		"acme-text": {"mode": "chat", "max_input_tokens": 272000, "max_output_tokens": 128000, "supported_output_modalities": ["text", "image"]},
		"acme-both": {"mode": "chat", "max_input_tokens": 272000, "max_output_tokens": 64000, "supported_output_modalities": ["text", "image"], "output_cost_per_image_token": 0.00003},
		"acme-embedding": {"mode": "embedding", "max_input_tokens": 8191, "max_output_tokens": 1536}
	}`, `{"acme-chat": {"mode": "chat", "max_input_tokens": 2000}}`)

	// The downloaded file wins, and a dated ID uses its undated row.
	require.Equal(t, 2000, s.ModelFacts("acme-chat").ContextTokens)
	require.Equal(t, 2000, s.ModelFacts(" ACME-chat-2026-01-02 ").ContextTokens)
	require.Equal(t, 5, s.ModelFacts("acme-old").ContextTokens)
	vision := s.ModelFacts("acme-vision")
	require.Equal(t, 9000, vision.ContextTokens)
	require.Equal(t, []string{"text", "image", "file"}, vision.Input)
	require.Equal(t, []string{"text"}, vision.Output)
	require.Equal(t, []string{"reasoning", "tools", "prompt_caching"}, vision.Capabilities)
	image := s.ModelFacts("acme-image")
	require.Equal(t, []string{"image"}, image.Output)
	require.Zero(t, image.MaxOutputTokens)
	text := s.ModelFacts("acme-text")
	require.Equal(t, 400000, text.ContextTokens, "the published window includes the output")
	require.Equal(t, []string{"text"}, text.Output, "image output needs a price")
	both := s.ModelFacts("acme-both")
	require.Equal(t, 272000, both.ContextTokens)
	require.Equal(t, []string{"text", "image"}, both.Output)
	embedding := s.ModelFacts("acme-embedding")
	require.Empty(t, embedding.Output)
	require.Zero(t, embedding.MaxOutputTokens, "a vector size is not an output limit")
	require.True(t, s.ModelFacts("broken").empty())
	require.True(t, s.ModelFacts("sample_spec").empty())

	// A changed file is noticed without a restart.
	require.NoError(t, os.WriteFile(s.getPricingFilePath(), []byte(`{"acme-chat": {"mode": "chat", "max_input_tokens": 3000}}`), 0o600))
	require.NoError(t, os.Chtimes(s.getPricingFilePath(), time.Now(), time.Now().Add(time.Hour)))
	require.Equal(t, 2000, s.ModelFacts("acme-chat").ContextTokens)
	s.facts.checked = time.Time{}
	require.Equal(t, 3000, s.ModelFacts("acme-chat").ContextTokens)
}

func TestModelFactsPrecedence(t *testing.T) {
	s := factsPricingService(t, `{"gpt-5.2": {"mode": "chat", "max_input_tokens": 300000, "max_output_tokens": 128000, "supports_reasoning": true}}`, "")
	auto := s.ModelFacts("gpt-5.2")
	require.Equal(t, "OpenAI", auto.Vendor)
	require.Equal(t, 300000, auto.ContextTokens, "the price file wins over the bundled window")
	require.NotEmpty(t, auto.Scores)
	// Without a price row the bundled file supplies the window.
	require.Equal(t, 1000000, s.ModelFacts("claude-opus-5-5").ContextTokens)
	// Only the vendor of an unknown model can be told from its name.
	require.Equal(t, ModelFacts{Vendor: "Anthropic"}, s.ModelFacts("claude-opus-99"))
	require.True(t, s.ModelFacts("o1x-custom").empty())
	require.True(t, (*PricingService)(nil).ModelFacts("house-model").empty())

	s.catalog.profiles = map[string]*CatalogProfile{"gpt-5.2": {Provider: "House", ContextTokens: 1000, Input: []string{"text"}, Capabilities: []string{"tools"}}}
	custom := s.ModelFacts("GPT-5.2")
	require.Equal(t, "House", custom.Vendor)
	require.Equal(t, 1000, custom.ContextTokens)
	require.Equal(t, 128000, custom.MaxOutputTokens)
	require.Equal(t, []string{"text"}, custom.Input)
	require.Equal(t, []string{"tools"}, custom.Capabilities)
	require.Equal(t, auto.Scores, custom.Scores)
	require.Equal(t, 300000, s.automaticModelFacts("gpt-5.2").ContextTokens)
}

func TestCatalogProfileSpecificationsAreValidated(t *testing.T) {
	p := &CatalogProfile{ContextTokens: 10, Input: []string{"image", "text", "image"}, Capabilities: []string{"tools", "reasoning"}}
	require.NoError(t, normalizeCatalogProfile(p))
	require.Equal(t, []string{"text", "image"}, p.Input)
	require.Equal(t, []string{"reasoning", "tools"}, p.Capabilities)
	for _, bad := range []*CatalogProfile{
		{ContextTokens: -1}, {MaxOutputTokens: 1_000_000_001}, {Input: []string{"smell"}}, {Output: []string{"Text"}}, {Capabilities: []string{"magic"}},
	} {
		require.Error(t, normalizeCatalogProfile(bad))
	}
}
