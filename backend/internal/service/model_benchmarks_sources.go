package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const maxBenchmarkPages = 20

func (s *PricingService) fetchRemoteBenchmarks(ctx context.Context, kind, u, apiKey string, now time.Time) (modelBenchmarks, []byte, error) {
	if kind == BenchmarkSourceCustomJSON {
		var headers map[string]string
		if key := strings.TrimSpace(apiKey); key != "" {
			headers = map[string]string{"x-api-key": key, "Accept": "application/json"}
		}
		body, err := s.fetchBenchmarkBody(ctx, u, headers)
		if err != nil {
			return modelBenchmarks{}, nil, fmt.Errorf("benchmark request failed: %s", catalogFetchReason(err))
		}
		return parseExternalBenchmarks(body, now)
	}
	if kind != BenchmarkSourceArtificialAnalysis {
		return modelBenchmarks{}, nil, invalidBenchmarks("Unsupported benchmark source kind.")
	}
	headers := map[string]string{"x-api-key": apiKey, "Accept": "application/json"}
	var allRows []aaModelRow
	indexVersion := ""
	for page := 1; page <= maxBenchmarkPages; page++ {
		pageURL := u
		if page > 1 {
			pageURL = u + "?page=" + strconv.Itoa(page)
		}
		body, err := s.fetchBenchmarkBody(ctx, pageURL, headers)
		if err != nil {
			return modelBenchmarks{}, nil, fmt.Errorf("benchmark request failed: %s", catalogFetchReason(err))
		}
		rows, ver, hasMore, err := decodeAAPage(body)
		if err != nil {
			return modelBenchmarks{}, nil, err
		}
		indexVersion = firstBenchmarkText(indexVersion, ver)
		allRows = append(allRows, rows...)
		if !hasMore || len(rows) == 0 {
			break
		}
	}
	return buildAABenchmarks(allRows, indexVersion, now)
}

func buildAABenchmarks(rows []aaModelRow, version string, now time.Time) (modelBenchmarks, []byte, error) {
	if len(rows) == 0 {
		return modelBenchmarks{}, nil, fmt.Errorf("no benchmark models returned by Artificial Analysis")
	}
	return buildNormalizedBenchmarkPayload(ModelScoreSource{
		Name: "Artificial Analysis", URL: "https://artificialanalysis.ai", Version: firstBenchmarkText(version, "API v2"), Updated: now.Format("2006-01-02"),
	}, convertAARows(rows))
}

type aaModelRow struct {
	ID           string `json:"id"`
	Slug         string `json:"slug"`
	Name         string `json:"name"`
	Creator      string `json:"creator"`
	ModelCreator struct {
		Name string `json:"name"`
	} `json:"model_creator"`
	Evaluations struct {
		Intelligence *float64 `json:"artificial_analysis_intelligence_index"`
		Coding       *float64 `json:"artificial_analysis_coding_index"`
		Agentic      *float64 `json:"artificial_analysis_agentic_index"`
	} `json:"evaluations"`
	Indices struct {
		Intelligence *float64 `json:"intelligence_index"`
		Coding       *float64 `json:"coding_index"`
		Agentic      *float64 `json:"agentic_index"`
	} `json:"indices"`
	Performance struct {
		MedianTPS *float64 `json:"median_output_tokens_per_second"`
		OutputTPS *float64 `json:"output_speed_tokens_per_second"`
	} `json:"performance"`
	PerformanceV3 struct {
		MedianTPS *float64 `json:"median_output_tokens_per_second"`
		MeanTPS   *float64 `json:"mean_output_tokens_per_second"`
	} `json:"performance_v3"`
	MedianOutputTPS *float64 `json:"median_output_tokens_per_second"`
}

func decodeAAPage(body []byte) ([]aaModelRow, string, bool, error) {
	var resp struct {
		Data                     []aaModelRow    `json:"data"`
		IntelligenceIndexVersion json.RawMessage `json:"intelligence_index_version"`
		PromptOptions            struct {
			IntelligenceIndexVersion json.RawMessage `json:"intelligence_index_version"`
		} `json:"prompt_options"`
		Pagination struct {
			HasMore bool `json:"has_more"`
		} `json:"pagination"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, "", false, fmt.Errorf("invalid Artificial Analysis JSON")
	}
	ver := firstBenchmarkText(parseJSONScalarString(resp.IntelligenceIndexVersion), parseJSONScalarString(resp.PromptOptions.IntelligenceIndexVersion))
	return resp.Data, ver, resp.Pagination.HasMore, nil
}

func parseJSONScalarString(raw json.RawMessage) string {
	raw = []byte(strings.TrimSpace(string(raw)))
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var n float64
	if json.Unmarshal(raw, &n) == nil && !math.IsNaN(n) && !math.IsInf(n, 0) {
		return strconv.FormatFloat(n, 'f', -1, 64)
	}
	return ""
}

// parseExternalBenchmarks accepts native benchmarks.json, newapi-model-kb models.json,
// or an Artificial Analysis API v2 envelope.
func parseExternalBenchmarks(body []byte, now time.Time) (modelBenchmarks, []byte, error) {
	var probe struct {
		Models []json.RawMessage `json:"models"`
		Data   []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &probe); err != nil {
		return modelBenchmarks{}, nil, fmt.Errorf("invalid benchmark JSON")
	}
	if len(probe.Data) > 0 && len(probe.Models) == 0 {
		rows, ver, _, err := decodeAAPage(body)
		if err != nil {
			return modelBenchmarks{}, nil, err
		}
		return buildAABenchmarks(rows, ver, now)
	}
	if len(probe.Models) == 0 {
		return modelBenchmarks{}, nil, fmt.Errorf("no benchmark models found in JSON")
	}
	var first map[string]json.RawMessage
	if json.Unmarshal(probe.Models[0], &first) == nil {
		if _, hasQuality := first["quality"]; hasQuality {
			return parseNewAPIModelKB(body, now)
		}
	}
	parsed, err := parseModelBenchmarks(body)
	if err != nil || len(parsed.models) == 0 {
		return modelBenchmarks{}, nil, fmt.Errorf("invalid or empty benchmarks.json")
	}
	parsed.source.Name = firstBenchmarkText(parsed.source.Name, "Artificial Analysis")
	parsed.source.Updated = firstBenchmarkText(parsed.source.Updated, now.Format("2006-01-02"))
	return buildNormalizedBenchmarkPayload(parsed.source, collectUniqueBenchmarkModels(parsed))
}

type kbModelEntry struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Creator       string   `json:"creator"`
	Aliases       []string `json:"aliases"`
	ContextTokens int      `json:"context_tokens"`
	OpenWeights   bool     `json:"open_weights"`
	Modalities    struct {
		In  []string `json:"in"`
		Out []string `json:"out"`
	} `json:"modalities"`
	Quality struct {
		Intelligence *float64 `json:"aa_intelligence_index"`
		Coding       *float64 `json:"aa_coding_index"`
		Agentic      *float64 `json:"aa_agentic_index"`
	} `json:"quality"`
	Speed struct {
		MedianTPS     *float64 `json:"median_tps"`
		MedianTokensS *float64 `json:"median_tokens_per_s"`
	} `json:"speed"`
}

var benchParenPattern = regexp.MustCompile(`\(([^)]*)\)`)

func splitBenchmarkEffort(id string) (string, string) {
	for _, effort := range modelEfforts {
		if base, ok := strings.CutSuffix(id, "-"+effort); ok && (effort != "high" || !strings.HasSuffix(id, "-xhigh")) {
			return base, effort
		}
	}
	return id, ""
}

func namedBenchmarkEffort(name string) string {
	for _, match := range benchParenPattern.FindAllStringSubmatch(name, -1) {
		first := modelSlug(strings.Split(match[1], ",")[0])
		if slices.Contains(modelEfforts, first) {
			return first
		}
	}
	return ""
}

func firstValidScore(vals ...*float64) *float64 {
	for _, v := range vals {
		if v != nil && !math.IsNaN(*v) && !math.IsInf(*v, 0) && *v > 0 {
			rounded := math.Round(*v*100) / 100
			return &rounded
		}
	}
	return nil
}

func hasQualityScore(s ModelScore) bool {
	return s.Intelligence != nil || s.Coding != nil || s.Agentic != nil
}

func hasAnyScore(s ModelScore) bool {
	return hasQualityScore(s) || s.TokensPerSecond != nil
}

func parseNewAPIModelKB(body []byte, now time.Time) (modelBenchmarks, []byte, error) {
	var file struct {
		Updated   string         `json:"updated"`
		UpdatedAt string         `json:"updated_at"`
		Version   string         `json:"index_version"`
		AAVersion string         `json:"aa_intelligence_index_version"`
		Models    []kbModelEntry `json:"models"`
	}
	if err := json.Unmarshal(body, &file); err != nil {
		return modelBenchmarks{}, nil, fmt.Errorf("invalid newapi-model-kb JSON")
	}
	knownIDs := make(map[string]bool, len(file.Models))
	for _, m := range file.Models {
		if id := modelSlug(m.ID); id != "" {
			knownIDs[id] = true
		}
		for _, a := range m.Aliases {
			if s := modelSlug(a); s != "" {
				knownIDs[s] = true
			}
		}
	}
	grouped := make(map[string]*benchmarkModel, len(file.Models))
	for _, m := range file.Models {
		id := modelSlug(m.ID)
		if id == "" {
			continue
		}
		base, effort := splitBenchmarkEffort(id)
		if effort == "" || !knownIDs[base] {
			base, effort = id, namedBenchmarkEffort(m.Name)
		}
		score := ModelScore{
			Effort:          effort,
			Intelligence:    firstValidScore(m.Quality.Intelligence),
			Coding:          firstValidScore(m.Quality.Coding),
			Agentic:         firstValidScore(m.Quality.Agentic),
			TokensPerSecond: firstValidScore(m.Speed.MedianTPS, m.Speed.MedianTokensS),
		}
		vendor, ctxTokens := strings.TrimSpace(m.Creator), m.ContextTokens
		if vendor == "OpenAI" && (ctxTokens == 272_000 || ctxTokens == 922_000) {
			ctxTokens += 128_000
		}
		entry := grouped[base]
		if entry == nil {
			entry = &benchmarkModel{
				ID: base, Vendor: vendor, ContextTokens: ctxTokens, OpenWeights: m.OpenWeights,
				Input: pickKnown(modelModalities, m.Modalities.In), Output: pickKnown(modelModalities, m.Modalities.Out),
			}
			grouped[base] = entry
		}
		entry.Vendor = firstBenchmarkText(entry.Vendor, vendor)
		entry.ContextTokens = max(entry.ContextTokens, ctxTokens)
		for _, a := range m.Aliases {
			if s := modelSlug(a); s != "" && s != base && !slices.Contains(entry.Aliases, s) {
				entry.Aliases = append(entry.Aliases, s)
			}
		}
		if hasAnyScore(score) {
			entry.Scores = appendOrReplaceScore(entry.Scores, score)
		}
	}
	models := finalizeGroupedModels(grouped, true)
	if len(models) == 0 {
		return modelBenchmarks{}, nil, fmt.Errorf("no usable benchmark models in newapi-model-kb JSON")
	}
	updated := now.Format("2006-01-02")
	if rawDate := firstBenchmarkText(strings.TrimSpace(file.UpdatedAt), strings.TrimSpace(file.Updated)); len(rawDate) >= 10 {
		updated = rawDate[:10]
	}
	return buildNormalizedBenchmarkPayload(ModelScoreSource{
		Name: "Artificial Analysis", URL: "https://artificialanalysis.ai",
		Version: firstBenchmarkText(strings.TrimSpace(file.Version), strings.TrimSpace(file.AAVersion), "4.3"), Updated: updated,
	}, models)
}

func convertAARows(rows []aaModelRow) []benchmarkModel {
	knownSlugs := make(map[string]bool, len(rows))
	for _, row := range rows {
		if s := modelSlug(firstBenchmarkText(row.Slug, row.ID)); s != "" {
			knownSlugs[s] = true
		}
	}
	grouped := make(map[string]*benchmarkModel, len(rows))
	for _, row := range rows {
		slug := modelSlug(firstBenchmarkText(row.Slug, row.ID))
		if slug == "" {
			continue
		}
		base, effort := splitBenchmarkEffort(slug)
		if effort == "" {
			effort = namedBenchmarkEffort(row.Name)
		} else if !knownSlugs[base] && strings.Count(base, "-") < 1 {
			base = slug
		}
		score := extractAAScore(row, effort)
		if !hasAnyScore(score) {
			continue
		}
		vendor := firstBenchmarkText(strings.TrimSpace(row.ModelCreator.Name), strings.TrimSpace(row.Creator), modelVendorByName(base))
		entry := grouped[base]
		if entry == nil {
			entry = &benchmarkModel{ID: base, Vendor: vendor}
			grouped[base] = entry
		}
		entry.Vendor = firstBenchmarkText(entry.Vendor, vendor)
		entry.Scores = appendOrReplaceScore(entry.Scores, score)
	}
	return finalizeGroupedModels(grouped, false)
}

func extractAAScore(row aaModelRow, effort string) ModelScore {
	return ModelScore{
		Effort:          effort,
		Intelligence:    firstValidScore(row.Evaluations.Intelligence, row.Indices.Intelligence),
		Coding:          firstValidScore(row.Evaluations.Coding, row.Indices.Coding),
		Agentic:         firstValidScore(row.Evaluations.Agentic, row.Indices.Agentic),
		TokensPerSecond: firstValidScore(row.Performance.MedianTPS, row.Performance.OutputTPS, row.PerformanceV3.MedianTPS, row.PerformanceV3.MeanTPS, row.MedianOutputTPS),
	}
}

func firstBenchmarkText(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func finalizeGroupedModels(grouped map[string]*benchmarkModel, keepContextOnly bool) []benchmarkModel {
	models := make([]benchmarkModel, 0, len(grouped))
	for _, entry := range grouped {
		if len(entry.Scores) == 0 && (!keepContextOnly || entry.ContextTokens == 0) {
			continue
		}
		sortModelScores(entry.Scores)
		models = append(models, *entry)
	}
	sort.Slice(models, func(i, j int) bool { return models[i].ID < models[j].ID })
	return models
}

func appendOrReplaceScore(scores []ModelScore, next ModelScore) []ModelScore {
	for i := range scores {
		if scores[i].Effort == next.Effort {
			scores[i] = next
			return scores
		}
	}
	return append(scores, next)
}

func sortModelScores(scores []ModelScore) {
	order := func(effort string) int {
		if effort == "" {
			return -1
		}
		if idx := slices.Index(modelEfforts, effort); idx >= 0 {
			return idx
		}
		return len(modelEfforts)
	}
	sort.Slice(scores, func(i, j int) bool { return order(scores[i].Effort) < order(scores[j].Effort) })
}

func buildNormalizedBenchmarkPayload(source ModelScoreSource, models []benchmarkModel) (modelBenchmarks, []byte, error) {
	payload := struct {
		Source  string           `json:"source"`
		URL     string           `json:"url"`
		Version string           `json:"index_version"`
		Updated string           `json:"updated"`
		Models  []benchmarkModel `json:"models"`
	}{source.Name, source.URL, source.Version, source.Updated, models}
	raw, err := json.Marshal(payload)
	if err != nil {
		return modelBenchmarks{}, nil, err
	}
	parsed, err := parseModelBenchmarks(raw)
	if err != nil {
		return modelBenchmarks{}, nil, err
	}
	return parsed, raw, nil
}

// mergeModelBenchmarks overlays synced entries onto bundled benchmarks so partial
// remote feeds preserve bundled specs while adding new models and fresh scores.
func mergeModelBenchmarks(base, overlay modelBenchmarks) modelBenchmarks {
	src := overlay.source
	if src.Name == "" {
		src = base.source
	}
	byID := make(map[string]*benchmarkModel, len(base.models)+len(overlay.models))
	for _, m := range collectUniqueBenchmarkModels(base) {
		copied := m
		byID[copied.ID] = &copied
	}
	for _, m := range collectUniqueBenchmarkModels(overlay) {
		if existing := byID[m.ID]; existing != nil {
			byID[m.ID] = mergeSingleBenchmark(*existing, m)
		} else {
			copied := m
			byID[copied.ID] = &copied
		}
	}
	out := modelBenchmarks{source: src, models: make(map[string]*benchmarkModel, len(byID)*2)}
	for id, m := range byID {
		out.models[id] = m
	}
	for _, m := range byID {
		for _, alias := range m.Aliases {
			if _, taken := out.models[alias]; !taken {
				out.models[alias] = m
			}
		}
	}
	return out
}

func preferSlice[T any](next, cur []T) []T {
	if len(next) > 0 {
		return next
	}
	return cur
}

func mergeSingleBenchmark(existing, next benchmarkModel) *benchmarkModel {
	existing.Vendor = firstBenchmarkText(next.Vendor, existing.Vendor)
	if next.ContextTokens > 0 {
		existing.ContextTokens = next.ContextTokens
	}
	existing.Input, existing.Output, existing.Strengths = preferSlice(next.Input, existing.Input), preferSlice(next.Output, existing.Output), preferSlice(next.Strengths, existing.Strengths)
	existing.Scores = mergeBenchmarkScores(existing.Scores, next.Scores)
	existing.OpenWeights = existing.OpenWeights || next.OpenWeights
	for _, a := range next.Aliases {
		if !slices.Contains(existing.Aliases, a) {
			existing.Aliases = append(existing.Aliases, a)
		}
	}
	return &existing
}

// mergeBenchmarkScores preserves bundled quality scores when a remote feed only
// supplies throughput (e.g. AA v5.1 performance_v3 for older models with null evaluations).
func mergeBenchmarkScores(existing, next []ModelScore) []ModelScore {
	if len(next) == 0 {
		return existing
	}
	if len(existing) == 0 || slices.ContainsFunc(next, hasQualityScore) {
		return next
	}
	merged := slices.Clone(existing)
	tpsByEffort := make(map[string]*float64, len(next))
	for _, s := range next {
		if s.TokensPerSecond != nil {
			tpsByEffort[s.Effort] = s.TokensPerSecond
		}
	}
	for i := range merged {
		if tps := tpsByEffort[merged[i].Effort]; tps != nil {
			merged[i].TokensPerSecond = tps
		} else if len(merged) == 1 && len(next) == 1 && next[0].Effort == "" && next[0].TokensPerSecond != nil {
			merged[0].TokensPerSecond = next[0].TokensPerSecond
		}
	}
	return merged
}
