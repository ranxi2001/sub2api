package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"
)

const (
	requestFailoverMinFirstOutputSeconds = 5
	requestFailoverMaxFirstOutputSeconds = 1800
	requestFailoverMaxTimeoutSwitches    = 5

	requestFailoverCacheTTL  = 60 * time.Second
	requestFailoverErrorTTL  = 5 * time.Second
	requestFailoverDBTimeout = 5 * time.Second
)

// RequestFailoverSettings controls how a request moves on when an account
// fails before the customer has received any output.
type RequestFailoverSettings struct {
	// Enabled turns on both rules: prefer an account at another provider, and
	// start a new upstream session when only the same provider is left.
	Enabled bool `json:"enabled"`
	// FirstOutputSeconds is how long a streaming request may stay silent
	// before it moves on. HighEffortFirstOutputSeconds is the longer wait for
	// requests that think for a long time before answering.
	FirstOutputSeconds           int `json:"first_output_seconds"`
	HighEffortFirstOutputSeconds int `json:"high_effort_first_output_seconds"`
	// MaxTimeoutSwitches limits how often one request may move on because of
	// silence. The attempt after the last switch waits without a limit, so the
	// customer still gets an answer. Zero turns the time limit off.
	MaxTimeoutSwitches int `json:"max_timeout_switches"`
}

func DefaultRequestFailoverSettings() RequestFailoverSettings {
	return RequestFailoverSettings{
		Enabled:                      true,
		FirstOutputSeconds:           30,
		HighEffortFirstOutputSeconds: 120,
		MaxTimeoutSwitches:           2,
	}
}

func (s RequestFailoverSettings) validate() error {
	for _, field := range []struct {
		name  string
		value int
	}{
		{"first_output_seconds", s.FirstOutputSeconds},
		{"high_effort_first_output_seconds", s.HighEffortFirstOutputSeconds},
	} {
		if field.value < requestFailoverMinFirstOutputSeconds || field.value > requestFailoverMaxFirstOutputSeconds {
			return fmt.Errorf("%s must be between %d-%d", field.name, requestFailoverMinFirstOutputSeconds, requestFailoverMaxFirstOutputSeconds)
		}
	}
	if s.HighEffortFirstOutputSeconds < s.FirstOutputSeconds {
		return errors.New("high_effort_first_output_seconds must not be shorter than first_output_seconds")
	}
	if s.MaxTimeoutSwitches < 0 || s.MaxTimeoutSwitches > requestFailoverMaxTimeoutSwitches {
		return fmt.Errorf("max_timeout_switches must be between 0-%d", requestFailoverMaxTimeoutSwitches)
	}
	return nil
}

type cachedRequestFailoverSettings struct {
	settings  RequestFailoverSettings
	expiresAt time.Time
}

// requestFailoverSettingsCache keeps the setting in memory because every
// gateway request reads it.
type requestFailoverSettingsCache struct {
	value atomic.Pointer[cachedRequestFailoverSettings]
	sf    singleflight.Group
	mu    sync.Mutex
	// saves counts successful saves, so a slow read that started before a save
	// cannot put the old value back.
	saves uint64
}

func (c *requestFailoverSettingsCache) store(settings RequestFailoverSettings, ttl time.Duration) {
	c.value.Store(&cachedRequestFailoverSettings{settings: settings, expiresAt: time.Now().Add(ttl)})
}

// GetRequestFailoverSettings reads the saved setting. A missing or damaged
// value means the defaults.
func (s *SettingService) GetRequestFailoverSettings(ctx context.Context) (*RequestFailoverSettings, error) {
	settings := DefaultRequestFailoverSettings()
	value, err := s.settingRepo.GetValue(ctx, SettingKeyRequestFailoverSettings)
	if err != nil {
		if errors.Is(err, ErrSettingNotFound) {
			return &settings, nil
		}
		return nil, fmt.Errorf("get request failover settings: %w", err)
	}
	if strings.TrimSpace(value) == "" {
		return &settings, nil
	}
	saved := settings
	if err := json.Unmarshal([]byte(value), &saved); err != nil {
		slog.Warn("request_failover_settings_invalid", "error", err)
		return &settings, nil
	}
	if err := saved.validate(); err != nil {
		slog.Warn("request_failover_settings_invalid", "error", err)
		return &settings, nil
	}
	return &saved, nil
}

// SetRequestFailoverSettings saves the setting. This node uses it at once;
// other nodes pick it up when their cached copy expires.
func (s *SettingService) SetRequestFailoverSettings(ctx context.Context, settings RequestFailoverSettings) error {
	if err := settings.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(settings)
	if err != nil {
		return fmt.Errorf("marshal request failover settings: %w", err)
	}
	cache := &s.requestFailoverCache
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if err := s.settingRepo.Set(ctx, SettingKeyRequestFailoverSettings, string(data)); err != nil {
		return err
	}
	cache.saves++
	cache.store(settings, requestFailoverCacheTTL)
	return nil
}

// requestFailoverSettings is the hot-path read. On a database error it keeps
// the last known value.
func (s *SettingService) requestFailoverSettings(ctx context.Context) RequestFailoverSettings {
	if s == nil || s.settingRepo == nil {
		return RequestFailoverSettings{}
	}
	cache := &s.requestFailoverCache
	if cached := cache.value.Load(); cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.settings
	}
	result, _, _ := cache.sf.Do("settings", func() (any, error) {
		cache.mu.Lock()
		saves := cache.saves
		cache.mu.Unlock()

		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), requestFailoverDBTimeout)
		defer cancel()
		settings, err := s.GetRequestFailoverSettings(dbCtx)

		cache.mu.Lock()
		defer cache.mu.Unlock()
		last := cache.value.Load()
		if last != nil && saves != cache.saves {
			return last.settings, nil
		}
		if err != nil {
			slog.Warn("request_failover_settings_read_failed", "error", err)
			fallback := DefaultRequestFailoverSettings()
			if last != nil {
				fallback = last.settings
			}
			cache.store(fallback, requestFailoverErrorTTL)
			return fallback, nil
		}
		cache.store(*settings, requestFailoverCacheTTL)
		return *settings, nil
	})
	settings, _ := result.(RequestFailoverSettings)
	return settings
}
