package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"golang.org/x/sync/singleflight"
)

const (
	accountAntiDistillationSettingPrefix = "account_anti_distillation:"
	accountAntiDistillationConfigTTL     = 10 * time.Second
	accountAntiDistillationCacheLimit    = 512
)

type AccountAntiDistillationConfig struct {
	Enabled      bool `json:"enabled"`
	PauseMinutes int  `json:"pause_minutes"`
}

func DefaultAccountAntiDistillationConfig() AccountAntiDistillationConfig {
	return AccountAntiDistillationConfig{PauseMinutes: 5}
}

type AccountAntiDistillationScope struct {
	UserID    int64
	AccountID int64
	Model     string
}

type AccountAntiDistillationCache interface {
	PauseRemaining(context.Context, AccountAntiDistillationScope) (time.Duration, error)
	Observe(context.Context, AccountAntiDistillationScope, string, bool, time.Duration, time.Time) (bool, time.Time, error)
}

type accountAntiDistillationCachedConfig struct {
	config    AccountAntiDistillationConfig
	expiresAt time.Time
}

type AccountAntiDistillationService struct {
	settings SettingRepository
	accounts AccountRepository
	cache    AccountAntiDistillationCache

	mu      sync.Mutex
	configs map[int64]accountAntiDistillationCachedConfig
	epoch   uint64
	loads   singleflight.Group
}

type accountAntiDistillationPauseCheckKey struct{}

type AccountAntiDistillationPauseCheck func(context.Context, int64, string) (time.Duration, error)

func WithAccountAntiDistillationPauseCheck(ctx context.Context, check AccountAntiDistillationPauseCheck) context.Context {
	if check == nil {
		return ctx
	}
	return context.WithValue(ctx, accountAntiDistillationPauseCheckKey{}, check)
}

func AccountEligibleForRequest(ctx context.Context, account *Account) bool {
	mode := RequestStreamModeFromContext(ctx)
	if !AccountEligibleForRequestStreamMode(account, mode) {
		return false
	}
	if account == nil || mode != RequestStreamModeNonStream {
		return account != nil
	}
	if !SupportsGroupAntiDistillation(account.Platform) {
		return true
	}
	model := groupAntiDistillationModel(ctx)
	if model == "" {
		return true
	}
	check, _ := ctx.Value(accountAntiDistillationPauseCheckKey{}).(AccountAntiDistillationPauseCheck)
	if check == nil {
		return true
	}
	remaining, err := check(ctx, account.ID, model)
	return err != nil || remaining <= 0
}

func NewAccountAntiDistillationService(settings SettingRepository, accounts AccountRepository, cache AccountAntiDistillationCache) *AccountAntiDistillationService {
	return &AccountAntiDistillationService{
		settings: settings,
		accounts: accounts,
		cache:    cache,
		configs:  make(map[int64]accountAntiDistillationCachedConfig),
	}
}

func accountAntiDistillationSettingKey(id int64) string {
	return accountAntiDistillationSettingPrefix + strconv.FormatInt(id, 10)
}

func (s *AccountAntiDistillationService) GetConfig(ctx context.Context, id int64) (*AccountAntiDistillationConfig, error) {
	if s == nil || s.settings == nil || s.accounts == nil {
		return nil, infraerrors.ServiceUnavailable("ACCOUNT_PROTECTION_UNAVAILABLE", "账号保护暂时不可用")
	}
	if id <= 0 {
		return nil, ErrAccountNotFound
	}
	account, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if account == nil {
		return nil, ErrAccountNotFound
	}
	cfg, err := s.getConfig(ctx, id)
	if err != nil {
		return nil, err
	}
	if !SupportsGroupAntiDistillation(account.Platform) {
		*cfg = DefaultAccountAntiDistillationConfig()
	}
	return cfg, nil
}


func (s *AccountAntiDistillationService) getConfig(ctx context.Context, id int64) (*AccountAntiDistillationConfig, error) {
	if s == nil || s.settings == nil {
		return nil, infraerrors.ServiceUnavailable("ACCOUNT_PROTECTION_UNAVAILABLE", "账号保护暂时不可用")
	}
	if id <= 0 {
		return nil, ErrAccountNotFound
	}
	now := time.Now()
	s.mu.Lock()
	if cached, ok := s.configs[id]; ok && now.Before(cached.expiresAt) {
		cfg := cached.config
		s.mu.Unlock()
		return &cfg, nil
	}
	s.mu.Unlock()

	loaded := s.loads.DoChan(strconv.FormatInt(id, 10), func() (any, error) {
		s.mu.Lock()
		epoch := s.epoch
		if cached, ok := s.configs[id]; ok && time.Now().Before(cached.expiresAt) {
			cfg := cached.config
			s.mu.Unlock()
			return cfg, nil
		}
		s.mu.Unlock()

		cfg, err := s.load(ctx, id)
		if err != nil {
			return nil, err
		}

		s.mu.Lock()
		if epoch == s.epoch {
			s.cacheConfigLocked(id, cfg, time.Now())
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
		cfg, ok := result.Val.(AccountAntiDistillationConfig)
		if !ok {
			return nil, errors.New("invalid account protection config result")
		}
		return &cfg, nil
	}
}

func (s *AccountAntiDistillationService) load(ctx context.Context, id int64) (AccountAntiDistillationConfig, error) {
	cfg := DefaultAccountAntiDistillationConfig()
	raw, err := s.settings.GetValue(ctx, accountAntiDistillationSettingKey(id))
	if err != nil && !errors.Is(err, ErrSettingNotFound) {
		return cfg, fmt.Errorf("read account protection config: %w", err)
	}
	if err == nil && strings.TrimSpace(raw) != "" {
		if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
			return cfg, errors.New("invalid stored account protection config")
		}
		if err := validateAccountAntiDistillationConfig(&cfg); err != nil {
			return cfg, err
		}
	}
	return cfg, nil
}

func (s *AccountAntiDistillationService) cacheConfigLocked(id int64, cfg AccountAntiDistillationConfig, now time.Time) {
	if len(s.configs) >= accountAntiDistillationCacheLimit {
		var oldestID int64
		var oldest time.Time
		for cachedID, cached := range s.configs {
			if !now.Before(cached.expiresAt) {
				delete(s.configs, cachedID)
			} else if oldest.IsZero() || cached.expiresAt.Before(oldest) {
				oldestID, oldest = cachedID, cached.expiresAt
			}
		}
		if len(s.configs) >= accountAntiDistillationCacheLimit {
			delete(s.configs, oldestID)
		}
	}
	s.configs[id] = accountAntiDistillationCachedConfig{
		config:    cfg,
		expiresAt: now.Add(accountAntiDistillationConfigTTL),
	}
}

func validateAccountAntiDistillationConfig(cfg *AccountAntiDistillationConfig) error {
	if cfg.PauseMinutes < 1 || cfg.PauseMinutes > 1440 {
		return infraerrors.BadRequest("INVALID_ACCOUNT_ANTI_DISTILLATION", "暂停请求时长必须为 1–1440 分钟")
	}
	return nil
}

func (s *AccountAntiDistillationService) SaveConfig(ctx context.Context, id int64, cfg AccountAntiDistillationConfig) error {
	if err := validateAccountAntiDistillationConfig(&cfg); err != nil {
		return err
	}
	if s == nil || s.settings == nil || s.accounts == nil {
		return infraerrors.ServiceUnavailable("ACCOUNT_PROTECTION_UNAVAILABLE", "账号保护暂时不可用")
	}
	account, err := s.accounts.GetByID(ctx, id)
	if err != nil {
		return err
	}
	if account == nil {
		return ErrAccountNotFound
	}
	if !SupportsGroupAntiDistillation(account.Platform) {
		return infraerrors.BadRequest("ACCOUNT_PROTECTION_UNSUPPORTED_PLATFORM", "仅 OpenAI 和 Claude 账号支持此保护")
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	if err := s.settings.Set(ctx, accountAntiDistillationSettingKey(id), string(raw)); err != nil {
		return err
	}

	s.mu.Lock()
	s.epoch++
	delete(s.configs, id)
	s.mu.Unlock()
	s.loads.Forget(strconv.FormatInt(id, 10))
	return nil
}

func (s *AccountAntiDistillationService) Check(ctx context.Context, scope AccountAntiDistillationScope) (time.Duration, error) {
	if s == nil || scope.UserID <= 0 || scope.AccountID <= 0 || strings.TrimSpace(scope.Model) == "" {
		return 0, nil
	}
	cfg, err := s.getConfig(ctx, scope.AccountID)
	if err != nil {
		return 0, err
	}
	if !cfg.Enabled {
		return 0, nil
	}
	if s.cache == nil {
		return 0, errors.New("account protection cache unavailable")
	}
	return s.cache.PauseRemaining(ctx, scope)
}

func (s *AccountAntiDistillationService) Observe(ctx context.Context, userID, accountID int64, model, requestID string, cacheReadTokens int64, startedAt time.Time) {
	if s == nil || userID <= 0 || accountID <= 0 || strings.TrimSpace(model) == "" || strings.TrimSpace(requestID) == "" || cacheReadTokens < 0 {
		return
	}
	cfg, err := s.getConfig(ctx, accountID)
	if err != nil || !cfg.Enabled || s.cache == nil {
		return
	}
	scope := AccountAntiDistillationScope{UserID: userID, AccountID: accountID, Model: model}
	_, _, _ = s.cache.Observe(ctx, scope, requestID, cacheReadTokens == 0, time.Duration(cfg.PauseMinutes)*time.Minute, startedAt)
}
