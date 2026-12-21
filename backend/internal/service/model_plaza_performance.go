package service

import (
	"context"
	"errors"
	"slices"
	"time"
)

const PlazaPerformanceHours = 24

// Each pair identifies a public model ID and its concrete platform.
type PlazaPerformanceModel struct {
	Platform string
	Model    string
}

// These counts stay internal. Averages must be weighted by their own sample counts.
type PlazaPerformanceHour struct {
	Start                      time.Time
	Success, Errors            int64
	TTFTSum, TTFTCount         int64
	DurationSum, DurationCount int64
}

type ModelPlazaPerformanceRepository interface {
	V2Enabled(ctx context.Context) (bool, error)
	Hourly(ctx context.Context, groupID int64, start time.Time, models []PlazaPerformanceModel) ([]PlazaPerformanceHour, error)
}

type PlazaPerformanceMetrics struct {
	SuccessRate  *float64 `json:"success_rate"`
	AvgTTFTMS    *float64 `json:"avg_ttft_ms"`
	AvgLatencyMS *float64 `json:"avg_latency_ms"`
}

type PlazaPerformance struct {
	Start         time.Time                                      `json:"start"`
	BucketSeconds int                                            `json:"bucket_seconds"`
	Summary       PlazaPerformanceMetrics                        `json:"summary"`
	Buckets       [PlazaPerformanceHours]PlazaPerformanceMetrics `json:"buckets"`
}

type ModelPlazaPerformanceService struct {
	plaza *ModelPlazaService
	repo  ModelPlazaPerformanceRepository
	keys  *APIKeyService
}

func NewModelPlazaPerformanceService(plaza *ModelPlazaService, repo ModelPlazaPerformanceRepository, keys *APIKeyService) *ModelPlazaPerformanceService {
	return &ModelPlazaPerformanceService{plaza: plaza, repo: repo, keys: keys}
}

// Enabled mirrors the passive aggregator: the V2 summary switch does not control V3.
// An unavailable monitor must not prevent the plaza from returning its prices.
func (s *ModelPlazaPerformanceService) Enabled(ctx context.Context, rt ModelPlazaRuntime) bool {
	if s == nil || s.repo == nil || !rt.Enabled || rt.Mode != ModelPlazaModeV2 || !rt.PerformanceEnabled || !rt.Monitor.PassiveAggregationAllowed() {
		return false
	}
	// The passive rollup has no tenant dimension. A subsite cannot opt into
	// exposing requests from other sites that share its group.
	if _, tenant := SubsiteTenantFromContext(ctx); tenant {
		return false
	}
	if rt.Monitor.V3Active() {
		return true
	}
	ctx, cancel := context.WithTimeout(ctx, 250*time.Millisecond)
	defer cancel()
	enabled, err := s.repo.V2Enabled(ctx)
	return err == nil && enabled
}

// PlazaGroupVisible is shared by listing and performance. A nil map means anonymous.
func PlazaGroupVisible(groupID int64, exclusive bool, allowed map[int64]struct{}, restrictPublic bool) bool {
	if !exclusive && (allowed == nil || !restrictPublic) {
		return true
	}
	_, ok := allowed[groupID]
	return ok
}

// Get returns nil for both hidden and nonexistent resources. The requested scope
// is intersected with this viewer's current plaza catalog on every request.
func (s *ModelPlazaPerformanceService) Get(ctx context.Context, rt ModelPlazaRuntime, userID, groupID int64, selected *PlazaPerformanceModel) (*PlazaPerformance, error) {
	if (rt.RequireAuth && userID <= 0) || !s.Enabled(ctx, rt) {
		return nil, nil
	}
	g, err := s.plaza.groupRepo.GetByIDLite(ctx, groupID)
	if errors.Is(err, ErrGroupNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if g == nil || g.ID != groupID || !g.IsActive() {
		return nil, nil
	}
	var allowed map[int64]struct{}
	var restrict bool
	if userID > 0 {
		if s.keys == nil || s.keys.userGroupRateRepo == nil {
			return nil, ErrServiceUnavailable
		}
		allowed, restrict, err = s.keys.GetUserGroupVisibility(ctx, userID)
		if err != nil {
			return nil, err
		}
	}
	if !PlazaGroupVisible(groupID, g.IsExclusive, allowed, restrict) {
		return nil, nil
	}
	var denied []string
	if userID > 0 {
		denied, err = s.keys.userGroupRateRepo.GetDeniedModelsByUserAndGroup(ctx, userID, groupID)
		if err != nil {
			return nil, err
		}
	}

	// channel_groups has a unique group_id. Load only the current group and
	// recheck its binding after loading the channel in case it moved.
	channelID, err := s.plaza.channelRepo.GetChannelIDByGroupID(ctx, groupID)
	if err != nil {
		return nil, err
	}
	var channels []*Channel
	if channelID != 0 {
		ch, err := s.plaza.channelRepo.GetByID(ctx, channelID)
		if errors.Is(err, ErrChannelNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if ch == nil || !ch.IsActive() || !slices.Contains(ch.GroupIDs, groupID) {
			return nil, nil
		}
		channels = []*Channel{ch}
	}
	accounts, err := s.plaza.plazaAccounts(ctx, []int64{groupID})
	if err != nil || len(accounts[groupID]) == 0 {
		return nil, err
	}
	models := s.plaza.pricedGroupModels(ctx, g, channels, accounts[groupID], selected, make(plazaDefaultPrices))
	pairs := make([]PlazaPerformanceModel, 0, len(models))
	for _, m := range models {
		if m.Name == ChannelMonitorV2OtherModel || UserGroupDeniesModel(denied, m.Name) {
			continue
		}
		pairs = append(pairs, PlazaPerformanceModel{Platform: m.Platform, Model: m.Name})
	}
	if len(pairs) == 0 {
		return nil, nil
	}
	start := time.Now().UTC().Truncate(time.Hour).Add(-(PlazaPerformanceHours - 1) * time.Hour)
	hours, err := s.repo.Hourly(ctx, groupID, start, pairs)
	if err != nil {
		return nil, err
	}
	return buildPlazaPerformance(start, hours), nil
}

func buildPlazaPerformance(start time.Time, hours []PlazaPerformanceHour) *PlazaPerformance {
	out := &PlazaPerformance{Start: start, BucketSeconds: 3600}
	var total PlazaPerformanceHour
	for _, h := range hours {
		offset := h.Start.Sub(start)
		if offset < 0 || offset >= PlazaPerformanceHours*time.Hour || offset%time.Hour != 0 || h.Success+h.Errors <= 0 {
			continue
		}
		out.Buckets[offset/time.Hour] = h.metrics()
		total.Success += h.Success
		total.Errors += h.Errors
		total.TTFTSum += h.TTFTSum
		total.TTFTCount += h.TTFTCount
		total.DurationSum += h.DurationSum
		total.DurationCount += h.DurationCount
	}
	out.Summary = total.metrics()
	return out
}

func (h PlazaPerformanceHour) metrics() PlazaPerformanceMetrics {
	ratio := func(sum float64, count int64) *float64 {
		if count <= 0 {
			return nil
		}
		v := sum / float64(count)
		return &v
	}
	return PlazaPerformanceMetrics{
		SuccessRate:  ratio(100*float64(h.Success), h.Success+h.Errors),
		AvgTTFTMS:    ratio(float64(h.TTFTSum), h.TTFTCount),
		AvgLatencyMS: ratio(float64(h.DurationSum), h.DurationCount),
	}
}
