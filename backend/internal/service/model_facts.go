package service

import (
	_ "embed"
	"encoding/json"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
)

// ModelFacts are a publisher's specifications of a public model ID. They only
// describe a model: billing, routing and admission never read them.
type ModelFacts struct {
	Vendor          string       `json:"vendor,omitempty"`
	ContextTokens   int          `json:"context_tokens,omitempty"`
	MaxOutputTokens int          `json:"max_output_tokens,omitempty"`
	Input           []string     `json:"input,omitempty"`
	Output          []string     `json:"output,omitempty"`
	Capabilities    []string     `json:"capabilities,omitempty"`
	Strengths       []string     `json:"strengths,omitempty"`
	OpenWeights     bool         `json:"open_weights,omitempty"`
	Scores          []ModelScore `json:"scores,omitempty"`

	// kind is the price file's mode, such as embedding or image_generation.
	kind string
}

// ModelScore is one independent measurement at a reasoning effort.
type ModelScore struct {
	Effort          string   `json:"effort,omitempty"`
	Intelligence    *float64 `json:"intelligence,omitempty"`
	Coding          *float64 `json:"coding,omitempty"`
	Agentic         *float64 `json:"agentic,omitempty"`
	TokensPerSecond *float64 `json:"tokens_per_second,omitempty"`
}

// ModelScoreSource must accompany every displayed score.
type ModelScoreSource struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Version string `json:"version"`
	Updated string `json:"updated"`
}

func (f ModelFacts) empty() bool {
	return f.Vendor == "" && f.ContextTokens == 0 && f.MaxOutputTokens == 0 && len(f.Input) == 0 &&
		len(f.Output) == 0 && len(f.Capabilities) == 0 && len(f.Strengths) == 0 && !f.OpenWeights && len(f.Scores) == 0
}

// Values and their display order. Operators can only choose from these.
var (
	modelModalities   = []string{"text", "image", "audio", "video", "file"}
	modelCapabilities = []string{"reasoning", "tools", "structured_output", "web_search", "computer_use", "prompt_caching"}
)

//go:embed modelfacts/benchmarks.json
var modelBenchmarksJSON []byte

type modelBenchmarks struct {
	source ModelScoreSource
	models map[string]*benchmarkModel // by slug, aliases included
}

type benchmarkModel struct {
	ID            string       `json:"id"`
	Vendor        string       `json:"vendor"`
	Aliases       []string     `json:"aliases"`
	ContextTokens int          `json:"context_tokens"`
	Input         []string     `json:"input"`
	Output        []string     `json:"output"`
	Strengths     []string     `json:"strengths"`
	OpenWeights   bool         `json:"open_weights"`
	Scores        []ModelScore `json:"scores"`
}

var loadModelBenchmarks = sync.OnceValue(func() modelBenchmarks {
	data, err := parseModelBenchmarks(modelBenchmarksJSON)
	if err != nil {
		logger.LegacyPrintf("service.model_facts", "[ModelFacts] Invalid bundled benchmarks: %v", err)
	}
	return data
})

func parseModelBenchmarks(body []byte) (modelBenchmarks, error) {
	var file struct {
		Source  string           `json:"source"`
		URL     string           `json:"url"`
		Version string           `json:"index_version"`
		Updated string           `json:"updated"`
		Models  []benchmarkModel `json:"models"`
	}
	if err := json.Unmarshal(body, &file); err != nil {
		return modelBenchmarks{}, err
	}
	out := modelBenchmarks{
		source: ModelScoreSource{Name: file.Source, URL: file.URL, Version: file.Version, Updated: file.Updated},
		models: make(map[string]*benchmarkModel, len(file.Models)),
	}
	for i := range file.Models {
		out.models[file.Models[i].ID] = &file.Models[i]
	}
	for i := range file.Models {
		for _, alias := range file.Models[i].Aliases {
			if _, taken := out.models[alias]; !taken {
				out.models[alias] = &file.Models[i]
			}
		}
	}
	return out, nil
}

var (
	modelSlugSeparators = regexp.MustCompile(`[^a-z0-9]+`)
	modelDateSuffix     = regexp.MustCompile(`-(?:20\d{6}|20\d{2}-\d{2}-\d{2})$`)
	claudeFamilyFirst   = regexp.MustCompile(`^claude-(opus|sonnet|haiku)-(\d+(?:-\d+)?)$`)
)

var modelEfforts = []string{"non-reasoning", "minimal", "low", "medium", "xhigh", "high", "max"}

func modelSlug(name string) string {
	return strings.Trim(modelSlugSeparators.ReplaceAllString(strings.ToLower(name), "-"), "-")
}

// find resolves spelling, release dates and the two orders of a Claude name.
// A name that ends in an effort keeps only the score of that effort.
func (b modelBenchmarks) find(name string) (*benchmarkModel, []ModelScore) {
	slug := modelSlug(name)
	lookup := func(slug string) *benchmarkModel {
		for _, id := range []string{slug, modelDateSuffix.ReplaceAllString(slug, "")} {
			if m := b.models[id]; m != nil {
				return m
			}
			if parts := claudeFamilyFirst.FindStringSubmatch(id); parts != nil {
				if m := b.models["claude-"+parts[2]+"-"+parts[1]]; m != nil {
					return m
				}
			}
		}
		return nil
	}
	if m := lookup(slug); m != nil {
		return m, m.Scores
	}
	for _, effort := range modelEfforts {
		base, ok := strings.CutSuffix(slug, "-"+effort)
		if !ok {
			continue
		}
		if m := lookup(base); m != nil {
			var scores []ModelScore
			for _, score := range m.Scores {
				if score.Effort == effort {
					scores = append(scores, score)
				}
			}
			return m, scores
		}
	}
	return nil, nil
}

// priceFileFacts reads the specification fields that the price cards leave out.
type priceFileFacts struct {
	Mode            string   `json:"mode"`
	ContextWindow   float64  `json:"context_window"`
	MaxInputTokens  float64  `json:"max_input_tokens"`
	MaxOutputTokens float64  `json:"max_output_tokens"`
	Input           []string `json:"supported_modalities"`
	Output          []string `json:"supported_output_modalities"`
	ImageCost       float64  `json:"output_cost_per_image"`
	ImageTokenCost  float64  `json:"output_cost_per_image_token"`
	Vision          bool     `json:"supports_vision"`
	PDFInput        bool     `json:"supports_pdf_input"`
	AudioInput      bool     `json:"supports_audio_input"`
	AudioOutput     bool     `json:"supports_audio_output"`
	VideoInput      bool     `json:"supports_video_input"`
	Reasoning       bool     `json:"supports_reasoning"`
	FunctionCalling bool     `json:"supports_function_calling"`
	ResponseSchema  bool     `json:"supports_response_schema"`
	WebSearch       bool     `json:"supports_web_search"`
	ComputerUse     bool     `json:"supports_computer_use"`
	SupportsPrompt  bool     `json:"supports_prompt_caching"`
}

func (p priceFileFacts) facts() ModelFacts {
	f := ModelFacts{kind: p.Mode}
	f.ContextTokens = modelTokenLimit(p.ContextWindow)
	if f.ContextTokens == 0 {
		f.ContextTokens = modelTokenLimit(p.MaxInputTokens)
		// OpenAI publishes a 400K or 1.05M window. The price file lists what is left
		// of it for input after 128K of output.
		if (f.ContextTokens == 272_000 || f.ContextTokens == 922_000) && p.MaxOutputTokens == 128_000 {
			f.ContextTokens += 128_000
		}
	}
	if p.Mode == "chat" || p.Mode == "responses" || p.Mode == "completion" {
		f.MaxOutputTokens = modelTokenLimit(p.MaxOutputTokens)
	}
	add := func(list *[]string, value string, on bool) {
		if on {
			*list = append(*list, value)
		}
	}
	input, output := slices.Clone(p.Input), slices.Clone(p.Output)
	add(&input, "text", p.Mode != "audio_transcription")
	add(&input, "image", p.Vision)
	add(&input, "audio", p.AudioInput || p.Mode == "audio_transcription")
	add(&input, "video", p.VideoInput)
	add(&input, "file", p.PDFInput)
	switch p.Mode {
	case "image_generation", "image_edit":
		add(&output, "image", true)
	case "video_generation":
		add(&output, "video", true)
	case "audio_speech":
		add(&output, "audio", true)
	case "embedding", "rerank", "moderation":
	default:
		// Some text models are listed with image output. Without a price for it, it is a mistake.
		if p.ImageCost <= 0 && p.ImageTokenCost <= 0 {
			output = slices.DeleteFunc(output, func(kind string) bool { return kind == "image" })
		}
		add(&output, "text", true)
		add(&output, "audio", p.AudioOutput)
	}
	f.Input, f.Output = pickKnown(modelModalities, input), pickKnown(modelModalities, output)
	var abilities []string
	add(&abilities, "reasoning", p.Reasoning)
	add(&abilities, "tools", p.FunctionCalling)
	add(&abilities, "structured_output", p.ResponseSchema)
	add(&abilities, "web_search", p.WebSearch)
	add(&abilities, "computer_use", p.ComputerUse)
	add(&abilities, "prompt_caching", p.SupportsPrompt)
	f.Capabilities = pickKnown(modelCapabilities, abilities)
	return f
}

func modelTokenLimit(v float64) int {
	if v < 1 || v > 1e9 {
		return 0
	}
	return int(v)
}

// pickKnown drops unknown and repeated values and restores the display order.
func pickKnown(known, values []string) []string {
	var out []string
	for _, value := range known {
		if slices.Contains(values, value) {
			out = append(out, value)
		}
	}
	return out
}

func parsePriceFileFacts(body []byte) (map[string]ModelFacts, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, err
	}
	out := make(map[string]ModelFacts, len(raw))
	for name, entry := range raw {
		var fields priceFileFacts
		// One malformed third-party row must not hide the others.
		if name == "sample_spec" || json.Unmarshal(entry, &fields) != nil {
			continue
		}
		out[strings.ToLower(name)] = fields.facts()
	}
	return out, nil
}

// modelFactsCache follows the local price files, which the pricing service
// downloads and reloads on its own schedule. It never touches the network.
type modelFactsCache struct {
	mu      sync.Mutex
	checked time.Time
	stamp   string
	models  map[string]ModelFacts
	bench   benchmarkRuntime
}

const modelFactsCheckInterval = time.Minute

func (s *PricingService) priceFileModelFacts() map[string]ModelFacts {
	c := &s.facts
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.models != nil && time.Since(c.checked) < modelFactsCheckInterval {
		return c.models
	}
	c.checked = time.Now()
	// The downloaded file overrides the one shipped with this release.
	files := []string{s.cfg.Pricing.FallbackFile, s.getPricingFilePath()}
	var stamp strings.Builder
	for _, file := range files {
		if info, err := os.Stat(file); err == nil {
			_, _ = stamp.WriteString(file + info.ModTime().String() + ";")
		}
	}
	if c.models != nil && c.stamp == stamp.String() {
		return c.models
	}
	models := make(map[string]ModelFacts)
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		parsed, err := parsePriceFileFacts(body)
		if err != nil {
			logger.LegacyPrintf("service.model_facts", "[ModelFacts] Skipped %s: %v", file, err)
			continue
		}
		for name, facts := range parsed {
			models[name] = facts
		}
	}
	c.stamp, c.models = stamp.String(), models
	return models
}

// Vendors of IDs that no bundled source describes, by the usual name prefix.
var modelVendorPrefixes = []struct{ prefix, vendor string }{
	{"claude", "Anthropic"}, {"gpt", "OpenAI"}, {"chatgpt", "OpenAI"}, {"codex", "OpenAI"}, {"sora", "OpenAI"},
	{"o1", "OpenAI"}, {"o3", "OpenAI"}, {"o4", "OpenAI"}, {"text-embedding-3", "OpenAI"},
	{"gemini", "Google"}, {"gemma", "Google"}, {"imagen", "Google"}, {"veo", "Google"},
	{"grok", "SpaceXAI"}, {"deepseek", "DeepSeek"}, {"kimi", "Kimi"}, {"moonshot", "Kimi"},
	{"glm", "Z AI"}, {"minimax", "MiniMax"}, {"abab", "MiniMax"}, {"qwen", "Alibaba"}, {"qwq", "Alibaba"}, {"wan", "Alibaba"},
	{"mimo", "Xiaomi"}, {"doubao", "ByteDance Seed"}, {"seedance", "ByteDance Seed"}, {"seedream", "ByteDance Seed"},
	{"hunyuan", "Tencent"}, {"mistral", "Mistral"}, {"codestral", "Mistral"}, {"devstral", "Mistral"}, {"llama", "Meta"},
}

func modelVendorByName(name string) string {
	slug := modelSlug(name)
	for _, rule := range modelVendorPrefixes {
		if rest, ok := strings.CutPrefix(slug, rule.prefix); ok && (rest == "" || rest[0] == '-' || rest[0] >= '0' && rest[0] <= '9') {
			return rule.vendor
		}
	}
	return ""
}

// automaticModelFacts combines the price file with the bundled benchmark file.
// Only the public ID is used: a mapped upstream model must stay private.
func (s *PricingService) automaticModelFacts(name string) ModelFacts {
	name = strings.ToLower(strings.TrimSpace(name))
	var f ModelFacts
	if s != nil && s.cfg != nil {
		files := s.priceFileModelFacts()
		var ok bool
		if f, ok = files[name]; !ok {
			f = files[modelDateSuffix.ReplaceAllString(name, "")]
		}
	}
	if known, scores := s.activeBenchmarks().find(name); known != nil {
		f.Vendor, f.Strengths, f.OpenWeights, f.Scores = known.Vendor, known.Strengths, known.OpenWeights, scores
		if f.ContextTokens == 0 {
			f.ContextTokens = known.ContextTokens
		}
		if len(f.Input) == 0 {
			f.Input = pickKnown(modelModalities, known.Input)
		}
		if len(f.Output) == 0 {
			f.Output = pickKnown(modelModalities, known.Output)
		}
	}
	if f.Vendor == "" {
		f.Vendor = modelVendorByName(name)
	}
	return f
}

// ModelFacts returns what may be shown for a public model ID. Operator values
// replace the automatic ones field by field.
func (s *PricingService) ModelFacts(name string) ModelFacts {
	f := s.automaticModelFacts(name)
	profile, provider := s.catalogProfile(name)
	if profile == nil {
		return f
	}
	if provider != "" && profile.Provider != "" {
		f.Vendor = provider
	}
	if profile.ContextTokens > 0 {
		f.ContextTokens = profile.ContextTokens
	}
	if profile.MaxOutputTokens > 0 {
		f.MaxOutputTokens = profile.MaxOutputTokens
	}
	if len(profile.Input) > 0 {
		f.Input = profile.Input
	}
	if len(profile.Output) > 0 {
		f.Output = profile.Output
	}
	if len(profile.Capabilities) > 0 {
		f.Capabilities = profile.Capabilities
	}
	return f
}
