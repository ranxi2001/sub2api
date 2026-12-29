//go:build unit

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

type memBenchmarkStore struct {
	mu   sync.Mutex
	vals map[string]string
}

func newMemBenchmarkStore() *memBenchmarkStore {
	return &memBenchmarkStore{vals: make(map[string]string)}
}

func (m *memBenchmarkStore) GetValue(_ context.Context, key string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.vals[key], nil
}

func (m *memBenchmarkStore) SetValue(_ context.Context, key, value string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.vals[key] = value
	return nil
}

type stubBenchmarkRemoteClient struct {
	PricingRemoteClient
	mu      sync.Mutex
	bodies  map[string][]byte
	errs    map[string]error
	headers map[string]map[string]string
	calls   []string
}

func (c *stubBenchmarkRemoteClient) FetchCatalogJSON(ctx context.Context, rawURL string) ([]byte, error) {
	return c.FetchCatalogJSONWithHeaders(ctx, rawURL, nil)
}

func (c *stubBenchmarkRemoteClient) FetchCatalogJSONWithHeaders(_ context.Context, rawURL string, headers map[string]string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls = append(c.calls, rawURL)
	if c.headers == nil {
		c.headers = make(map[string]map[string]string)
	}
	copied := make(map[string]string, len(headers))
	for k, v := range headers {
		copied[k] = v
	}
	c.headers[rawURL] = copied
	if err, ok := c.errs[rawURL]; ok {
		return nil, err
	}
	body, ok := c.bodies[rawURL]
	if !ok {
		return nil, fmt.Errorf("HTTP 404")
	}
	return body, nil
}

func newTestBenchmarkService(store benchmarkStore, remote PricingRemoteClient, allowedHosts ...string) *PricingService {
	cfg := &config.Config{}
	cfg.Security.URLAllowlist.PricingHosts = allowedHosts
	s := NewPricingService(cfg, remote)
	s.facts.bench.store = store
	return s
}

func TestBenchmarkConfigureAndSecurityBoundaries(t *testing.T) {
	ctx := context.Background()
	store := newMemBenchmarkStore()
	svc := newTestBenchmarkService(store, &stubBenchmarkRemoteClient{}, "benchmarks.example.org")

	// Reject invalid URLs, hosts, intervals, and keys.
	badInputs := []BenchmarkConfigureInput{
		{Revision: 0, SourceKind: "unknown", URL: "https://artificialanalysis.ai/api/v2/language/models/free"},
		{Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: "http://raw.githubusercontent.com/a/b.json"},
		{Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: "https://evil.example.net/models.json"},
		{Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: "https://user:pass@raw.githubusercontent.com/a/b.json"},
		{Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: "https://raw.githubusercontent.com/a/b.json?token=1"},
		{Revision: 0, SourceKind: BenchmarkSourceArtificialAnalysis, URL: "https://raw.githubusercontent.com/a/b.json"},
		{Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: "https://benchmarks.example.org/b.json", CheckMinutes: 10},
		{Revision: 0, SourceKind: BenchmarkSourceBundled, CheckMinutes: 60},
		{Revision: 0, SourceKind: BenchmarkSourceArtificialAnalysis, APIKey: "bad\nkey"},
	}
	for i, in := range badInputs {
		_, err := svc.ConfigureBenchmarks(ctx, in)
		require.Error(t, err, "case %d", i)
	}

	// Save AA config with API key; verify key is stored but never returned.
	st, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 0, SourceKind: BenchmarkSourceArtificialAnalysis, APIKey: "aa-secret-key", CheckMinutes: 1440,
	})
	require.NoError(t, err)
	require.Equal(t, int64(1), st.Revision)
	require.Equal(t, defaultArtificialAnalysisURL, st.URL)
	require.True(t, st.HasAPIKey)
	require.True(t, st.UsingBundled)
	rawResp, err := json.Marshal(st)
	require.NoError(t, err)
	require.NotContains(t, string(rawResp), "aa-secret-key")

	// Stale revision is rejected.
	_, err = svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{Revision: 0, SourceKind: BenchmarkSourceBundled})
	require.Error(t, err)

	// Updating interval without APIKey preserves existing key; ClearAPIKey removes it.
	st, err = svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 1, SourceKind: BenchmarkSourceArtificialAnalysis, CheckMinutes: 360,
	})
	require.NoError(t, err)
	require.True(t, st.HasAPIKey)

	st, err = svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 2, SourceKind: BenchmarkSourceArtificialAnalysis, ClearAPIKey: true, CheckMinutes: 0,
	})
	require.NoError(t, err)
	require.False(t, st.HasAPIKey)
}

func TestBenchmarkSyncArtificialAnalysisPaginatedAndOverlay(t *testing.T) {
	ctx := context.Background()
	store := newMemBenchmarkStore()
	remote := &stubBenchmarkRemoteClient{
		bodies: map[string][]byte{
			defaultArtificialAnalysisURL: []byte(`{
				"intelligence_index_version": 5,
				"pagination": {"page": 1, "has_more": true},
				"data": [
					{
						"slug": "claude-sonnet-5-6-low",
						"name": "Claude Sonnet 5.6 (Low)",
						"model_creator": {"name": "Anthropic"},
						"evaluations": {"artificial_analysis_intelligence_index": 49.2, "artificial_analysis_coding_index": 77.5},
						"performance": {"median_output_tokens_per_second": 91.4}
					},
					{
						"slug": "claude-sonnet-5-6-high",
						"name": "Claude Sonnet 5.6 (High)",
						"model_creator": {"name": "Anthropic"},
						"evaluations": {"artificial_analysis_intelligence_index": 56.8, "artificial_analysis_coding_index": 84.1, "artificial_analysis_agentic_index": 61.3},
						"performance": {"median_output_tokens_per_second": 88.2}
					}
				]
			}`),
			defaultArtificialAnalysisURL + "?page=2": []byte(`{
				"intelligence_index_version": 5,
				"pagination": {"page": 2, "has_more": false},
				"data": [
					{
						"slug": "claude-opus-5",
						"name": "Claude Opus 5 (High)",
						"creator": "Anthropic",
						"indices": {"intelligence_index": 52.5, "coding_index": 80.0},
						"performance": {"output_speed_tokens_per_second": 60.0}
					}
				]
			}`),
		},
	}
	svc := newTestBenchmarkService(store, remote)
	require.Empty(t, svc.ModelFacts("claude-sonnet-5-6").Scores)

	_, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 0, SourceKind: BenchmarkSourceArtificialAnalysis, APIKey: "aa-live-token", CheckMinutes: 1440,
	})
	require.NoError(t, err)

	st, err := svc.SyncBenchmarks(ctx, 1)
	require.NoError(t, err)
	require.False(t, st.UsingBundled)
	require.Equal(t, "5", st.ActiveSource.Version)
	require.Equal(t, "OK · 2 models", st.LastResult)
	require.Equal(t, "aa-live-token", remote.headers[defaultArtificialAnalysisURL]["x-api-key"])
	require.Equal(t, "aa-live-token", remote.headers[defaultArtificialAnalysisURL+"?page=2"]["x-api-key"])

	// New model gets synced scores across both efforts.
	sonnet := svc.ModelFacts("claude-sonnet-5-6")
	require.Equal(t, "Anthropic", sonnet.Vendor)
	require.Len(t, sonnet.Scores, 2)
	require.Equal(t, "low", sonnet.Scores[0].Effort)
	require.Equal(t, 49.2, *sonnet.Scores[0].Intelligence)
	require.Equal(t, "high", sonnet.Scores[1].Effort)
	require.Equal(t, 56.8, *sonnet.Scores[1].Intelligence)
	require.Equal(t, 61.3, *sonnet.Scores[1].Agentic)

	// Existing bundled model gets refreshed score while preserving bundled context/modalities.
	opus := svc.ModelFacts("claude-opus-5")
	require.Equal(t, 1000000, opus.ContextTokens)
	require.Equal(t, []string{"text", "image"}, opus.Input)
	require.Len(t, opus.Scores, 1)
	require.Equal(t, 52.5, *opus.Scores[0].Intelligence)

	// Plaza VisibleFacts reports the live synced source metadata.
	plaza := NewModelPlazaService(nil, nil, svc, NewBillingService(nil, svc), nil, nil)
	_, src := plaza.VisibleFacts([]string{"claude-sonnet-5-6"}, true)
	require.NotNil(t, src)
	require.Equal(t, "5", src.Version)

	// Another node reloads the synced snapshot from shared storage.
	peer := newTestBenchmarkService(store, remote)
	require.NoError(t, peer.refreshBenchmarks(ctx))
	require.Len(t, peer.ModelFacts("claude-sonnet-5-6").Scores, 2)

	// Resetting to bundled restores built-in data cleanly.
	reset, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: st.Revision, SourceKind: BenchmarkSourceBundled, ResetToBundled: true,
	})
	require.NoError(t, err)
	require.True(t, reset.UsingBundled)
	require.Empty(t, svc.ModelFacts("claude-sonnet-5-6").Scores)
}

func TestBenchmarkSyncExternalFormatsAndFailurePreservation(t *testing.T) {
	ctx := context.Background()
	store := newMemBenchmarkStore()
	kbURL := defaultNewAPIModelKBURL
	remote := &stubBenchmarkRemoteClient{
		bodies: map[string][]byte{
			kbURL: []byte(`{
				"updated_at": "2026-12-28T12:00:00Z",
				"index_version": "4.5",
				"models": [
					{
						"id": "gpt-6-3-astra",
						"name": "GPT 6.3 Astra",
						"creator": "OpenAI",
						"aliases": ["gpt-6.3-astra"],
						"context_tokens": 922000,
						"modalities": {"in": ["text", "image"], "out": ["text"]},
						"quality": {"aa_intelligence_index": 62.1, "aa_coding_index": 89.4},
						"speed": {"median_tps": 140.5}
					}
				]
			}`),
		},
	}
	svc := newTestBenchmarkService(store, remote)
	st, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: kbURL, CheckMinutes: 1440,
	})
	require.NoError(t, err)

	st, err = svc.SyncBenchmarks(ctx, st.Revision)
	require.NoError(t, err)
	require.Equal(t, "4.5", st.ActiveSource.Version)
	require.Equal(t, "2026-12-28", st.ActiveSource.Updated)
	astra := svc.ModelFacts("gpt-6.3-astra")
	require.Equal(t, 1050000, astra.ContextTokens, "OpenAI 922K window expands to 1.05M")
	require.Len(t, astra.Scores, 1)
	require.Equal(t, 62.1, *astra.Scores[0].Intelligence)

	// Failed sync records error but keeps the previous active snapshot intact.
	remote.bodies[kbURL] = []byte(`{"not":"valid"}`)
	_, err = svc.SyncBenchmarks(ctx, st.Revision)
	require.Error(t, err)
	require.Len(t, svc.ModelFacts("gpt-6.3-astra").Scores, 1)

	// Scheduled sync skips until interval elapses, then runs when due.
	remote.bodies[kbURL] = []byte(`{
		"source": "Artificial Analysis",
		"url": "https://artificialanalysis.ai",
		"index_version": "4.6",
		"updated": "2026-12-29",
		"models": [{"id": "gpt-6-3-astra", "vendor": "OpenAI", "scores": [{"intelligence": 65.0}]}]
	}`)
	now := time.Now().UTC()
	require.NoError(t, svc.syncBenchmarksIfDue(ctx, now.Add(time.Hour)))
	require.Equal(t, "4.5", svc.BenchmarkSource().Version)
	require.NoError(t, svc.syncBenchmarksIfDue(ctx, now.Add(25*time.Hour)))
	require.Equal(t, "4.6", svc.BenchmarkSource().Version)
	require.Equal(t, 65.0, *svc.ModelFacts("gpt-6.3-astra").Scores[0].Intelligence)

	// Scheduled AA sync silently skips when no API key is configured.
	st, err = svc.BenchmarksStatus(ctx)
	require.NoError(t, err)
	_, err = svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: st.Revision, SourceKind: BenchmarkSourceArtificialAnalysis, CheckMinutes: 1440,
	})
	require.NoError(t, err)
	require.NoError(t, svc.syncBenchmarksIfDue(ctx, now.Add(48*time.Hour)))
}

func TestBenchmarkSyncAAv2PerformanceV3AndSpeedOnlyOverlay(t *testing.T) {
	ctx := context.Background()
	store := newMemBenchmarkStore()
	remote := &stubBenchmarkRemoteClient{
		bodies: map[string][]byte{
			defaultArtificialAnalysisURL: []byte(`{
				"intelligence_index_version": 5.1,
				"pagination": {"page": 1, "has_more": false},
				"data": [
					{
						"slug": "claude-opus-5-6",
						"name": "Claude Opus 5.6 (Max, Default Fallback)",
						"model_creator": {"name": "Anthropic"},
						"evaluations": {
							"artificial_analysis_intelligence_index": 65,
							"artificial_analysis_coding_index": null,
							"artificial_analysis_agentic_index": null
						},
						"performance": {"median_output_tokens_per_second": null},
						"performance_v3": {"mean_output_tokens_per_second": 123.4}
					},
					{
						"slug": "claude-fable-5",
						"name": "Claude Fable 5 (Max, Opus 4.8 Fallback)",
						"model_creator": {"name": "Anthropic"},
						"evaluations": {
							"artificial_analysis_intelligence_index": null,
							"artificial_analysis_coding_index": null,
							"artificial_analysis_agentic_index": null
						},
						"performance": {"median_output_tokens_per_second": null},
						"performance_v3": {"mean_output_tokens_per_second": 82}
					}
				]
			}`),
		},
	}
	svc := newTestBenchmarkService(store, remote)
	_, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 0, SourceKind: BenchmarkSourceArtificialAnalysis, APIKey: "aa-v51-token",
	})
	require.NoError(t, err)

	st, err := svc.SyncBenchmarks(ctx, 1)
	require.NoError(t, err)
	require.Equal(t, "5.1", st.ActiveSource.Version)

	// AA v5.1 new model reads TPS from performance_v3.mean_output_tokens_per_second.
	opus56 := svc.ModelFacts("claude-opus-5-6")
	require.Len(t, opus56.Scores, 1)
	require.Equal(t, "max", opus56.Scores[0].Effort)
	require.NotNil(t, opus56.Scores[0].Intelligence)
	require.Equal(t, 65.0, *opus56.Scores[0].Intelligence)
	require.NotNil(t, opus56.Scores[0].TokensPerSecond)
	require.Equal(t, 123.4, *opus56.Scores[0].TokensPerSecond)

	// Bundled model with speed-only AA v5.1 row preserves bundled quality scores and refreshes TPS.
	fable := svc.ModelFacts("claude-fable-5")
	require.Len(t, fable.Scores, 1)
	require.Equal(t, "max", fable.Scores[0].Effort)
	require.NotNil(t, fable.Scores[0].Intelligence)
	require.Equal(t, 49.6, *fable.Scores[0].Intelligence)
	require.NotNil(t, fable.Scores[0].Coding)
	require.Equal(t, 76.5, *fable.Scores[0].Coding)
	require.NotNil(t, fable.Scores[0].Agentic)
	require.Equal(t, 50.7, *fable.Scores[0].Agentic)
	require.NotNil(t, fable.Scores[0].TokensPerSecond)
	require.Equal(t, 82.0, *fable.Scores[0].TokensPerSecond)
}

func TestBenchmarkSyncNewAPIModelKBSchemaV2(t *testing.T) {
	ctx := context.Background()
	store := newMemBenchmarkStore()
	kbURL := defaultNewAPIModelKBURL
	remote := &stubBenchmarkRemoteClient{
		bodies: map[string][]byte{
			kbURL: []byte(`{
				"schema_version": 2,
				"updated": "2026-10-20",
				"aa_intelligence_index_version": "4.3",
				"models": [
					{
						"id": "claude-fable-5",
						"name": "Claude Fable 5 (Max, Opus 4.8 Fallback)",
						"creator": "Anthropic",
						"context_tokens": 1000000,
						"modalities": {"in": ["text", "image"], "out": ["text"]},
						"quality": {"aa_intelligence_index": 49.6, "aa_coding_index": 76.5, "aa_agentic_index": 50.7},
						"speed": {"median_tokens_per_s": 65.7}
					}
				]
			}`),
		},
	}
	svc := newTestBenchmarkService(store, remote)
	st, err := svc.ConfigureBenchmarks(ctx, BenchmarkConfigureInput{
		Revision: 0, SourceKind: BenchmarkSourceCustomJSON, URL: kbURL,
	})
	require.NoError(t, err)
	st, err = svc.SyncBenchmarks(ctx, st.Revision)
	require.NoError(t, err)
	require.Equal(t, "4.3", st.ActiveSource.Version)
	require.Equal(t, "2026-10-20", st.ActiveSource.Updated)

	fable := svc.ModelFacts("claude-fable-5")
	require.Len(t, fable.Scores, 1)
	require.NotNil(t, fable.Scores[0].TokensPerSecond)
	require.Equal(t, 65.7, *fable.Scores[0].TokensPerSecond)
}
