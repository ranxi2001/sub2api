package service

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/Wei-Shaw/sub2api/internal/util/urlvalidator"
)

const (
	settingModelBenchmarksConfig   = "model_benchmarks_config"
	settingModelBenchmarksSnapshot = "model_benchmarks_snapshot"

	BenchmarkSourceBundled            = ""
	BenchmarkSourceArtificialAnalysis = "artificial_analysis"
	BenchmarkSourceCustomJSON         = "custom_json"

	defaultArtificialAnalysisURL = "https://artificialanalysis.ai/api/v2/language/models/free"
	defaultNewAPIModelKBURL      = "https://raw.githubusercontent.com/shirosoralumie648/newapi-model-kb/main/models.json"

	maxBenchmarkSnapshotBytes = 8 << 20
	benchmarkRefreshInterval  = 30 * time.Second
)

type benchmarkStore interface {
	GetValue(ctx context.Context, key string) (string, error)
	SetValue(ctx context.Context, key, value string) error
}

type sqlBenchmarkStore struct{ db *sql.DB }

func (s sqlBenchmarkStore) GetValue(ctx context.Context, key string) (string, error) {
	var value string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key=$1`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s sqlBenchmarkStore) SetValue(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES ($1, $2, NOW()) ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=NOW()`,
		key, value,
	)
	return err
}

// benchmarkRuntime keeps the active benchmark snapshot and cross-instance sync
// state inside PricingService.facts without expanding pricing_service.go.
type benchmarkRuntime struct {
	mu           sync.Mutex
	store        benchmarkStore
	active       atomic.Pointer[modelBenchmarks]
	snapshotHash string
	nextRefresh  time.Time
	nextDueCheck time.Time
}

type benchmarkSyncConfig struct {
	Revision      int64      `json:"revision"`
	SourceKind    string     `json:"source_kind"`
	URL           string     `json:"url"`
	APIKey        string     `json:"api_key,omitempty"`
	CheckMinutes  int        `json:"check_minutes"`
	LastCheckedAt *time.Time `json:"last_checked_at,omitempty"`
	LastSyncedAt  *time.Time `json:"last_synced_at,omitempty"`
	LastResult    string     `json:"last_result,omitempty"`
	SnapshotHash  string     `json:"snapshot_hash,omitempty"`
	ModelCount    int        `json:"model_count,omitempty"`
}

// BenchmarkConfigureInput is the admin request body for updating benchmark sync settings.
type BenchmarkConfigureInput struct {
	Revision       int64  `json:"revision"`
	SourceKind     string `json:"source_kind"`
	URL            string `json:"url"`
	APIKey         string `json:"api_key"`
	ClearAPIKey    bool   `json:"clear_api_key"`
	CheckMinutes   int    `json:"check_minutes"`
	ResetToBundled bool   `json:"reset_to_bundled"`
}

// BenchmarkStatusResponse is the admin-facing status view. Raw API keys are never returned.
type BenchmarkStatusResponse struct {
	Revision      int64             `json:"revision"`
	SourceKind    string            `json:"source_kind"`
	URL           string            `json:"url"`
	HasAPIKey     bool              `json:"has_api_key"`
	CheckMinutes  int               `json:"check_minutes"`
	UsingBundled  bool              `json:"using_bundled"`
	ActiveSource  ModelScoreSource  `json:"active_source"`
	ModelCount    int               `json:"model_count"`
	BundledCount  int               `json:"bundled_count"`
	SnapshotHash  string            `json:"snapshot_hash"`
	LastCheckedAt *time.Time        `json:"last_checked_at"`
	LastSyncedAt  *time.Time        `json:"last_synced_at"`
	LastResult    string            `json:"last_result"`
	Presets       map[string]string `json:"presets"`
}

func invalidBenchmarks(msg string) error {
	return infraerrors.BadRequest("INVALID_BENCHMARKS_CONFIG", msg)
}

func staleBenchmarks() error {
	return infraerrors.Conflict("BENCHMARKS_CONFIG_CHANGED", "Benchmark settings changed. Refresh and try again.")
}

func (s *PricingService) benchmarkStorage() benchmarkStore {
	if s == nil {
		return nil
	}
	if s.facts.bench.store != nil {
		return s.facts.bench.store
	}
	if s.catalog.db != nil {
		return sqlBenchmarkStore{db: s.catalog.db}
	}
	return nil
}

func (s *PricingService) activeBenchmarks() modelBenchmarks {
	if s != nil {
		if ptr := s.facts.bench.active.Load(); ptr != nil {
			return *ptr
		}
	}
	return loadModelBenchmarks()
}

// BenchmarkSource returns the metadata of the currently active benchmark dataset.
func (s *PricingService) BenchmarkSource() ModelScoreSource { return s.activeBenchmarks().source }

func (s *PricingService) readBenchmarkConfig(ctx context.Context) (benchmarkSyncConfig, error) {
	store := s.benchmarkStorage()
	if store == nil {
		return benchmarkSyncConfig{}, nil
	}
	raw, err := store.GetValue(ctx, settingModelBenchmarksConfig)
	if err != nil || strings.TrimSpace(raw) == "" {
		return benchmarkSyncConfig{}, err
	}
	var cfg benchmarkSyncConfig
	return cfg, json.Unmarshal([]byte(raw), &cfg)
}

func (s *PricingService) writeBenchmarkConfig(ctx context.Context, cfg benchmarkSyncConfig) error {
	store := s.benchmarkStorage()
	if store == nil {
		return invalidBenchmarks("Benchmark storage unavailable.")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	return store.SetValue(ctx, settingModelBenchmarksConfig, string(raw))
}

func (s *PricingService) storeActiveBenchmarks(b *modelBenchmarks, hash string) {
	s.facts.bench.mu.Lock()
	s.facts.bench.active.Store(b)
	s.facts.bench.snapshotHash = hash
	s.facts.bench.mu.Unlock()
}

// refreshBenchmarks reloads the persisted synced snapshot if another node updated it.
func (s *PricingService) refreshBenchmarks(ctx context.Context) error {
	store := s.benchmarkStorage()
	if store == nil {
		return nil
	}
	cfg, err := s.readBenchmarkConfig(ctx)
	if err != nil {
		return err
	}
	s.facts.bench.mu.Lock()
	unchanged := cfg.SnapshotHash == s.facts.bench.snapshotHash
	s.facts.bench.mu.Unlock()
	if unchanged {
		return nil
	}
	raw := ""
	if cfg.SnapshotHash != "" {
		if raw, err = store.GetValue(ctx, settingModelBenchmarksSnapshot); err != nil {
			return err
		}
	}
	if strings.TrimSpace(raw) == "" {
		s.storeActiveBenchmarks(nil, "")
		return nil
	}
	parsed, err := parseModelBenchmarks([]byte(raw))
	if err != nil {
		return err
	}
	merged := mergeModelBenchmarks(loadModelBenchmarks(), parsed)
	s.storeActiveBenchmarks(&merged, cfg.SnapshotHash)
	return nil
}

// tickBenchmarks runs inside the existing price catalog worker loop.
func (s *PricingService) tickBenchmarks(ctx context.Context, now time.Time) {
	if s == nil || s.benchmarkStorage() == nil {
		return
	}
	s.facts.bench.mu.Lock()
	doRefresh := !now.Before(s.facts.bench.nextRefresh)
	if doRefresh {
		s.facts.bench.nextRefresh = now.Add(benchmarkRefreshInterval)
	}
	doDue := s.cfg != nil && s.cfg.RunsBackgroundJobs() && !now.Before(s.facts.bench.nextDueCheck)
	if doDue {
		s.facts.bench.nextDueCheck = now.Add(time.Minute)
	}
	s.facts.bench.mu.Unlock()
	if doRefresh {
		if err := s.refreshBenchmarks(ctx); err != nil {
			logger.LegacyPrintf("service.model_facts", "[Benchmarks] Refresh failed: %v", err)
		}
	}
	if doDue {
		if err := s.syncBenchmarksIfDue(ctx, now); err != nil {
			logger.LegacyPrintf("service.model_facts", "[Benchmarks] Scheduled sync failed: %v", err)
		}
	}
}

func (s *PricingService) syncBenchmarksIfDue(ctx context.Context, now time.Time) error {
	cfg, err := s.readBenchmarkConfig(ctx)
	if err != nil || cfg.CheckMinutes <= 0 || cfg.SourceKind == BenchmarkSourceBundled || cfg.URL == "" {
		return err
	}
	if cfg.SourceKind == BenchmarkSourceArtificialAnalysis && strings.TrimSpace(cfg.APIKey) == "" {
		return nil
	}
	if cfg.LastCheckedAt != nil && now.Before(cfg.LastCheckedAt.Add(time.Duration(cfg.CheckMinutes)*time.Minute)) {
		return nil
	}
	_, err = s.SyncBenchmarks(ctx, cfg.Revision)
	return err
}

func (s *PricingService) benchmarkURL(kind, raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	switch kind {
	case BenchmarkSourceBundled:
		return "", nil
	case BenchmarkSourceArtificialAnalysis:
		if raw == "" {
			raw = defaultArtificialAnalysisURL
		}
	case BenchmarkSourceCustomJSON:
		if raw == "" {
			return "", invalidBenchmarks("Provide an HTTPS JSON URL for the benchmark source.")
		}
	default:
		return "", invalidBenchmarks("Unsupported benchmark source kind.")
	}
	u, err := url.Parse(raw)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || len(raw) > 2048 {
		return "", invalidBenchmarks("Use a public HTTPS benchmark URL without credentials or query parameters.")
	}
	var hosts []string
	if s != nil && s.cfg != nil {
		hosts = slices.Clone(s.cfg.Security.URLAllowlist.PricingHosts)
	}
	hosts = append(hosts, "artificialanalysis.ai", "raw.githubusercontent.com")
	validated, err := urlvalidator.ValidateHTTPSURL(raw, urlvalidator.ValidationOptions{AllowedHosts: hosts, RequireAllowlist: true})
	if err != nil {
		return "", invalidBenchmarks("Benchmark source must use HTTPS and an allowed host.")
	}
	if kind == BenchmarkSourceArtificialAnalysis && !strings.EqualFold(u.Hostname(), "artificialanalysis.ai") {
		return "", invalidBenchmarks("Artificial Analysis source must use artificialanalysis.ai.")
	}
	return validated, nil
}

// BenchmarksStatus returns the current benchmark configuration and active metadata.
func (s *PricingService) BenchmarksStatus(ctx context.Context) (*BenchmarkStatusResponse, error) {
	if err := s.refreshBenchmarks(ctx); err != nil {
		logger.LegacyPrintf("service.model_facts", "[Benchmarks] Status refresh failed: %v", err)
	}
	cfg, err := s.readBenchmarkConfig(ctx)
	if err != nil {
		return nil, err
	}
	bundled, active := loadModelBenchmarks(), s.activeBenchmarks()
	return &BenchmarkStatusResponse{
		Revision:      cfg.Revision,
		SourceKind:    cfg.SourceKind,
		URL:           cfg.URL,
		HasAPIKey:     strings.TrimSpace(cfg.APIKey) != "",
		CheckMinutes:  cfg.CheckMinutes,
		UsingBundled:  s.facts.bench.active.Load() == nil,
		ActiveSource:  active.source,
		ModelCount:    uniqueBenchmarkCount(active),
		BundledCount:  uniqueBenchmarkCount(bundled),
		SnapshotHash:  cfg.SnapshotHash,
		LastCheckedAt: cfg.LastCheckedAt,
		LastSyncedAt:  cfg.LastSyncedAt,
		LastResult:    cfg.LastResult,
		Presets: map[string]string{
			"artificial_analysis_free": defaultArtificialAnalysisURL,
			"artificial_analysis_pro":  "https://artificialanalysis.ai/api/v2/language/models",
			"newapi_model_kb":          defaultNewAPIModelKBURL,
		},
	}, nil
}

// ConfigureBenchmarks saves source settings and optionally resets back to bundled data.
func (s *PricingService) ConfigureBenchmarks(ctx context.Context, input BenchmarkConfigureInput) (*BenchmarkStatusResponse, error) {
	store := s.benchmarkStorage()
	if store == nil {
		return nil, invalidBenchmarks("Benchmark storage unavailable.")
	}
	kind := strings.TrimSpace(input.SourceKind)
	u, err := s.benchmarkURL(kind, input.URL)
	if err != nil {
		return nil, err
	}
	if input.CheckMinutes < 0 || input.CheckMinutes > 43200 || (input.CheckMinutes > 0 && (input.CheckMinutes < 60 || kind == BenchmarkSourceBundled)) {
		return nil, invalidBenchmarks("Choose manual checks or an interval between 60 and 43200 minutes.")
	}
	if len(input.APIKey) > 512 || strings.ContainsAny(input.APIKey, "\r\n") {
		return nil, invalidBenchmarks("Invalid benchmark API key.")
	}
	if err := s.applyBenchmarkConfig(ctx, store, input, kind, u); err != nil {
		return nil, err
	}
	return s.BenchmarksStatus(ctx)
}

func (s *PricingService) applyBenchmarkConfig(ctx context.Context, store benchmarkStore, input BenchmarkConfigureInput, kind, u string) error {
	s.facts.bench.mu.Lock()
	defer s.facts.bench.mu.Unlock()
	cfg, err := s.readBenchmarkConfig(ctx)
	if err != nil {
		return err
	}
	if input.Revision != cfg.Revision {
		return staleBenchmarks()
	}
	if cfg.URL != u || cfg.SourceKind != kind {
		cfg.LastResult = ""
	}
	cfg.SourceKind, cfg.URL, cfg.CheckMinutes = kind, u, input.CheckMinutes
	switch {
	case input.ClearAPIKey:
		cfg.APIKey = ""
	case strings.TrimSpace(input.APIKey) != "":
		cfg.APIKey = strings.TrimSpace(input.APIKey)
	}
	if input.ResetToBundled || kind == BenchmarkSourceBundled {
		if err := store.SetValue(ctx, settingModelBenchmarksSnapshot, ""); err != nil {
			return err
		}
		cfg.SnapshotHash, cfg.ModelCount, cfg.LastSyncedAt = "", 0, nil
		if input.ResetToBundled {
			cfg.LastResult = ""
		}
		s.facts.bench.active.Store(nil)
		s.facts.bench.snapshotHash = ""
	}
	cfg.Revision++
	return s.writeBenchmarkConfig(ctx, cfg)
}

// SyncBenchmarks fetches the configured remote benchmark source, persists the
// normalized snapshot, and hot-reloads the in-memory benchmark index.
func (s *PricingService) SyncBenchmarks(ctx context.Context, revision int64) (*BenchmarkStatusResponse, error) {
	store := s.benchmarkStorage()
	if store == nil {
		return nil, invalidBenchmarks("Benchmark storage unavailable.")
	}
	s.facts.bench.mu.Lock()
	cfg, err := s.readBenchmarkConfig(ctx)
	s.facts.bench.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if revision != cfg.Revision {
		return nil, staleBenchmarks()
	}
	if cfg.SourceKind == BenchmarkSourceBundled || cfg.URL == "" {
		return nil, invalidBenchmarks("Choose a remote benchmark source first.")
	}
	if cfg.SourceKind == BenchmarkSourceArtificialAnalysis && strings.TrimSpace(cfg.APIKey) == "" {
		return nil, invalidBenchmarks("Artificial Analysis API requires an API key.")
	}
	u, err := s.benchmarkURL(cfg.SourceKind, cfg.URL)
	if err != nil {
		return nil, err
	}
	now := time.Now().UTC()
	parsed, serialized, fetchErr := s.fetchRemoteBenchmarks(ctx, cfg.SourceKind, u, cfg.APIKey, now)
	if err := s.commitBenchmarkSync(ctx, store, cfg.Revision, now, parsed, serialized, fetchErr); err != nil {
		return nil, err
	}
	return s.BenchmarksStatus(ctx)
}

func (s *PricingService) commitBenchmarkSync(ctx context.Context, store benchmarkStore, expectedRev int64, now time.Time, parsed modelBenchmarks, serialized []byte, fetchErr error) error {
	s.facts.bench.mu.Lock()
	defer s.facts.bench.mu.Unlock()
	latest, err := s.readBenchmarkConfig(ctx)
	if err != nil {
		return err
	}
	if latest.Revision != expectedRev {
		return staleBenchmarks()
	}
	latest.LastCheckedAt = &now
	if fetchErr != nil || len(serialized) > maxBenchmarkSnapshotBytes {
		latest.LastResult = "benchmark snapshot exceeds 8 MiB limit"
		if fetchErr != nil {
			latest.LastResult = fetchErr.Error()
		}
		latest.Revision++
		_ = s.writeBenchmarkConfig(ctx, latest)
		return invalidBenchmarks(latest.LastResult)
	}
	hash := fmt.Sprintf("%x", sha256.Sum256(serialized))
	if err := store.SetValue(ctx, settingModelBenchmarksSnapshot, string(serialized)); err != nil {
		return err
	}
	count := uniqueBenchmarkCount(parsed)
	latest.SnapshotHash, latest.ModelCount, latest.LastSyncedAt = hash, count, &now
	latest.LastResult = fmt.Sprintf("OK · %d models", count)
	latest.Revision++
	if err := s.writeBenchmarkConfig(ctx, latest); err != nil {
		return err
	}
	merged := mergeModelBenchmarks(loadModelBenchmarks(), parsed)
	s.facts.bench.active.Store(&merged)
	s.facts.bench.snapshotHash = hash
	return nil
}

type catalogHeaderReader interface {
	FetchCatalogJSONWithHeaders(ctx context.Context, rawURL string, headers map[string]string) ([]byte, error)
}

func (s *PricingService) fetchBenchmarkBody(ctx context.Context, rawURL string, headers map[string]string) ([]byte, error) {
	if s.remoteClient == nil {
		return nil, fmt.Errorf("benchmark HTTP client unavailable")
	}
	if hr, ok := s.remoteClient.(catalogHeaderReader); ok {
		return hr.FetchCatalogJSONWithHeaders(ctx, rawURL, headers)
	}
	if len(headers) > 0 {
		return nil, fmt.Errorf("benchmark HTTP client does not support authentication headers")
	}
	if cr, ok := s.remoteClient.(catalogReader); ok {
		return cr.FetchCatalogJSON(ctx, rawURL)
	}
	return nil, fmt.Errorf("benchmark HTTP client unavailable")
}

func collectUniqueBenchmarkModels(b modelBenchmarks) []benchmarkModel {
	seen := make(map[string]bool, len(b.models))
	out := make([]benchmarkModel, 0, len(b.models))
	for _, m := range b.models {
		if m != nil && !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, *m)
		}
	}
	slices.SortFunc(out, func(a, b benchmarkModel) int { return strings.Compare(a.ID, b.ID) })
	return out
}

func uniqueBenchmarkCount(b modelBenchmarks) int { return len(collectUniqueBenchmarkModels(b)) }
