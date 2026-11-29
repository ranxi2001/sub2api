package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/sync/singleflight"
)

const (
	groupAntiDistillationSettingPrefix = "group_anti_distillation:"
	groupAntiDistillationConfigTTL     = 10 * time.Second
	groupAntiDistillationCacheLimit    = 512
)

// GroupAntiDistillationConfig belongs to a group, never to an upstream account.
// The zero-cache signal is a protection heuristic, not proof of distillation.
type GroupAntiDistillationConfig struct {
	Enabled      bool `json:"enabled"`
	PauseMinutes int  `json:"pause_minutes"`
}

func DefaultGroupAntiDistillationConfig() GroupAntiDistillationConfig {
	return GroupAntiDistillationConfig{PauseMinutes: 5}
}

type groupAntiDistillationCachedConfig struct {
	config    GroupAntiDistillationConfig
	expiresAt time.Time
}

// GroupAntiDistillationScope shares API keys, but isolates groups and requested models.
// The model is the client-facing name captured before routing/model mapping.
type GroupAntiDistillationScope struct {
	UserID  int64
	GroupID int64
	Model   string
}

func SupportsGroupAntiDistillation(platform string) bool {
	return platform == PlatformOpenAI || platform == PlatformAnthropic
}

type groupAntiDistillationModelKey struct{}

func WithGroupAntiDistillationModel(ctx context.Context, model string) context.Context {
	return context.WithValue(ctx, groupAntiDistillationModelKey{}, strings.TrimSpace(model))
}

func groupAntiDistillationModel(ctx context.Context) string {
	model, _ := ctx.Value(groupAntiDistillationModelKey{}).(string)
	return model
}

// GroupAntiDistillationCache owns atomic per-scope evidence and pause state.
// Adapters must deduplicate logical request IDs and never extend active pauses.
type GroupAntiDistillationCache interface {
	PauseRemaining(ctx context.Context, scope GroupAntiDistillationScope) (time.Duration, error)
	Observe(ctx context.Context, scope GroupAntiDistillationScope, requestID string, zero bool, pause time.Duration, startedAt time.Time) (bool, time.Time, error)
}

type GroupAntiDistillationService struct {
	settings SettingRepository
	groups   GroupRepository
	cache    GroupAntiDistillationCache
	users    UserRepository
	email    *EmailService

	mu            sync.Mutex
	configs       map[int64]groupAntiDistillationCachedConfig
	configEpoch   uint64
	configLoads   singleflight.Group
	notifications chan struct{}
}

func NewGroupAntiDistillationService(settings SettingRepository, groups GroupRepository, cache GroupAntiDistillationCache, users UserRepository, email *EmailService) *GroupAntiDistillationService {
	return &GroupAntiDistillationService{
		settings: settings, groups: groups, cache: cache, users: users, email: email,
		configs: make(map[int64]groupAntiDistillationCachedConfig), notifications: make(chan struct{}, 8),
	}
}

// WithGroupAntiDistillationRequestStart marks the original request/WS turn start.
// This allows late completions from before a pause to be discarded after expiry.
func WithGroupAntiDistillationRequestStart(ctx context.Context, startedAt time.Time) context.Context {
	return context.WithValue(ctx, groupAntiDistillationRequestStartKey{}, startedAt)
}

type groupAntiDistillationRequestStartKey struct{}

func groupAntiDistillationSettingKey(groupID int64) string {
	return groupAntiDistillationSettingPrefix + strconv.FormatInt(groupID, 10)
}

// GetConfig uses a bounded, short-lived cache independent of API-key auth cache.
// A disabled group never checks a user's shared pause state.
func (s *GroupAntiDistillationService) GetConfig(ctx context.Context, groupID int64) (*GroupAntiDistillationConfig, error) {
	if s == nil || s.settings == nil || s.groups == nil {
		return nil, infraerrors.ServiceUnavailable("GROUP_PROTECTION_UNAVAILABLE", "分组保护暂时不可用")
	}
	if groupID <= 0 {
		return nil, ErrGroupNotFound
	}
	now := time.Now()
	s.mu.Lock()
	if cached, ok := s.configs[groupID]; ok && now.Before(cached.expiresAt) {
		cfg := cached.config
		s.mu.Unlock()
		return &cfg, nil
	}
	s.mu.Unlock()
	// A waiting caller can cancel independently; unrelated groups never wait on
	// each other's SQL while holding the cache lock.
	loaded := s.configLoads.DoChan(strconv.FormatInt(groupID, 10), func() (any, error) {
		s.mu.Lock()
		epoch := s.configEpoch
		if cached, ok := s.configs[groupID]; ok && time.Now().Before(cached.expiresAt) {
			cfg := cached.config
			s.mu.Unlock()
			return cfg, nil
		}
		s.mu.Unlock()
		loadedAt := time.Now()
		cfg, err := s.loadConfig(ctx, groupID)
		if err != nil {
			return nil, err
		}
		s.mu.Lock()
		if epoch == s.configEpoch {
			s.cacheConfigLocked(groupID, cfg, loadedAt)
		}
		s.mu.Unlock()
		return cfg, nil
	})
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-loaded:
		if result.Err != nil {
			return nil, result.Err
		}
		cfg, ok := result.Val.(GroupAntiDistillationConfig)
		if !ok {
			return nil, errors.New("invalid group protection config result")
		}
		return &cfg, nil
	}
}

func (s *GroupAntiDistillationService) loadConfig(ctx context.Context, groupID int64) (GroupAntiDistillationConfig, error) {
	group, err := s.groups.GetByIDLite(ctx, groupID)
	if err != nil {
		return GroupAntiDistillationConfig{}, err
	}
	if group == nil {
		return GroupAntiDistillationConfig{}, ErrGroupNotFound
	}
	cfg := DefaultGroupAntiDistillationConfig()
	if SupportsGroupAntiDistillation(group.Platform) {
		raw, err := s.settings.GetValue(ctx, groupAntiDistillationSettingKey(groupID))
		if err != nil && !errors.Is(err, ErrSettingNotFound) {
			return cfg, fmt.Errorf("read group protection config: %w", err)
		}
		if err == nil && strings.TrimSpace(raw) != "" {
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				return cfg, errors.New("invalid stored group protection config")
			}
			if err := validateGroupAntiDistillationConfig(&cfg); err != nil {
				return cfg, err
			}
		}
	}
	return cfg, nil
}

func validateGroupAntiDistillationConfig(cfg *GroupAntiDistillationConfig) error {
	if cfg.PauseMinutes < 1 || cfg.PauseMinutes > 1440 {
		return infraerrors.BadRequest("INVALID_GROUP_ANTI_DISTILLATION", "暂停请求时长必须为 1–1440 分钟")
	}
	return nil
}

// SaveConfig updates only this group's independent setting. It does not save the
// rest of the group form or invalidate unrelated users or accounts.
func (s *GroupAntiDistillationService) SaveConfig(ctx context.Context, groupID int64, cfg GroupAntiDistillationConfig) error {
	if err := validateGroupAntiDistillationConfig(&cfg); err != nil {
		return err
	}
	if s == nil || s.groups == nil || s.settings == nil {
		return infraerrors.ServiceUnavailable("GROUP_PROTECTION_UNAVAILABLE", "分组保护暂时不可用")
	}
	group, err := s.groups.GetByIDLite(ctx, groupID)
	if err != nil {
		return err
	}
	if group == nil {
		return ErrGroupNotFound
	}
	if !SupportsGroupAntiDistillation(group.Platform) {
		return infraerrors.BadRequest("GROUP_PROTECTION_UNSUPPORTED_PLATFORM", "仅 OpenAI 和 Claude 分组支持此保护")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.settings.Set(ctx, groupAntiDistillationSettingKey(groupID), string(raw)); err != nil {
		return err
	}
	s.mu.Lock()
	s.configEpoch++
	delete(s.configs, groupID)
	s.mu.Unlock()
	// In-flight reads from before the save may finish, but cannot repopulate the
	// cache. Invalidation instead of setting avoids concurrent-save cache races.
	s.configLoads.Forget(strconv.FormatInt(groupID, 10))
	return nil
}

func (s *GroupAntiDistillationService) cacheConfigLocked(groupID int64, cfg GroupAntiDistillationConfig, now time.Time) {
	if s.configs == nil {
		s.configs = make(map[int64]groupAntiDistillationCachedConfig)
	}
	if len(s.configs) >= groupAntiDistillationCacheLimit {
		var oldestID int64
		var oldest time.Time
		for id, cached := range s.configs {
			if !now.Before(cached.expiresAt) {
				delete(s.configs, id)
			} else if oldest.IsZero() || cached.expiresAt.Before(oldest) {
				oldestID, oldest = id, cached.expiresAt
			}
		}
		if len(s.configs) >= groupAntiDistillationCacheLimit {
			delete(s.configs, oldestID)
		}
	}
	s.configs[groupID] = groupAntiDistillationCachedConfig{config: cfg, expiresAt: now.Add(groupAntiDistillationConfigTTL)}
}

// Check returns the remaining pause for enabled groups only. Errors must be
// treated as fail-open by admission; storage failures never establish a pause.
func (s *GroupAntiDistillationService) Check(ctx context.Context, scope GroupAntiDistillationScope) (time.Duration, error) {
	if s == nil || scope.UserID <= 0 || scope.GroupID <= 0 || scope.Model == "" {
		return 0, nil
	}
	cfg, err := s.GetConfig(ctx, scope.GroupID)
	if err != nil {
		return 0, err
	}
	if !cfg.Enabled {
		return 0, nil
	}
	if s.cache == nil {
		return 0, errors.New("group protection cache unavailable")
	}
	return s.cache.PauseRemaining(ctx, scope)
}

// Observe is intentionally separate from billing's lossy usage queue. Callers
// supply only final, successful text-generation results with an explicit valid
// cached-token count. Unknown counts, failures and synthetic defaults are not
// samples. requestID must identify one logical non-streaming gateway request.
func (s *GroupAntiDistillationService) Observe(ctx context.Context, key *APIKey, model, requestID string, cacheReadTokens int) {
	if s == nil || key == nil || key.UserID <= 0 || key.Group == nil || !SupportsGroupAntiDistillation(key.Group.Platform) || strings.TrimSpace(model) == "" || cacheReadTokens < 0 || strings.TrimSpace(requestID) == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cfg, err := s.GetConfig(ctx, key.Group.ID)
	if err != nil {
		slog.Warn("group zero-cache protection config unavailable", "group_id", key.Group.ID)
		return
	}
	if !cfg.Enabled || s.cache == nil {
		return
	}
	triggered, until, err := s.observe(ctx, GroupAntiDistillationScope{UserID: key.UserID, GroupID: key.Group.ID, Model: strings.TrimSpace(model)}, requestID, cacheReadTokens, time.Duration(cfg.PauseMinutes)*time.Minute)
	if err != nil {
		slog.Warn("group zero-cache protection observation unavailable", "group_id", key.Group.ID)
		return
	}
	if triggered {
		slog.Info("group zero-cache protection paused new requests", "user_id", key.UserID, "group_id", key.Group.ID, "pause_minutes", cfg.PauseMinutes)
		s.notify(key.UserID, until)
	}
}

func (s *GroupAntiDistillationService) observe(ctx context.Context, scope GroupAntiDistillationScope, requestID string, cacheReadTokens int, pause time.Duration) (bool, time.Time, error) {
	startedAt, _ := ctx.Value(groupAntiDistillationRequestStartKey{}).(time.Time)
	return s.cache.Observe(ctx, scope, requestID, cacheReadTokens == 0, pause, startedAt)
}

func (s *GroupAntiDistillationService) notify(userID int64, until time.Time) {
	if s.email == nil || s.users == nil {
		slog.Warn("group zero-cache protection email unavailable", "user_id", userID)
		return
	}
	// No idle goroutines or unbounded request-triggered work. The pause remains
	// authoritative even when SMTP is unavailable or notification capacity is full.
	select {
	case s.notifications <- struct{}{}:
	default:
		slog.Warn("group zero-cache protection email capacity exceeded", "user_id", userID)
		return
	}
	go func() {
		defer func() { <-s.notifications }()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		user, err := s.users.GetByID(ctx, userID)
		if err != nil || user == nil || strings.TrimSpace(user.Email) == "" {
			slog.Warn("group zero-cache protection email recipient unavailable", "user_id", userID)
			return
		}
		body := fmt.Sprintf("<p>您在同一分组、同一模型的最近 20 条有效非流式请求中，至少 18 条明确报告缓存读取为 0，已触发分组的零缓存保护。</p><p>新请求暂停至 %s（UTC）；仅影响触发保护的分组和模型的非流式新请求，流式请求仍可使用，已有响应继续完成。可在恢复后重试，或选择未启用此保护的分组。</p><p>零缓存只是保护信号，不代表已认定蒸馏。如有疑问请联系站点管理员。</p>", until.UTC().Format("2006-01-02 15:04:05"))
		if s.email.SendEmail(ctx, user.Email, "请求暂时暂停：分组零缓存保护", body) == nil {
			return
		}
		// An uncertain SMTP acknowledgement must not cause a duplicate email.
		// SMTP errors may include recipient addresses, so do not log raw errors.
		slog.Warn("group zero-cache protection email delivery failed", "user_id", userID)
	}()
}
