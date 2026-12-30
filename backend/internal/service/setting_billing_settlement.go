package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const (
	// Store the currency and rate together so every reader sees the same revision.
	SettingKeyBillingSettlement = "billing_settlement"
	SettingKeyBillingFirstCNY   = "billing_settlement_first_cny"
	minBillingUSDToCNYRate      = 0.000001
	maxBillingUSDToCNYRate      = 1_000_000
	billingSettlementCacheTTL   = 5 * time.Second
	billingSettlementRetryTTL   = time.Second
	billingSettlementDBTimeout  = 3 * time.Second
)

// BillingSettlementConfig describes the unit of new usage charges. A positive
// USDToCNYRate means 1 USD equals that many CNY. USD mode keeps legacy billing.
type BillingSettlementConfig struct {
	Currency     string  `json:"billing_settlement_currency"`
	USDToCNYRate float64 `json:"billing_usd_to_cny_rate"`
}

type billingSettlementCacheEntry struct {
	config    BillingSettlementConfig
	expiresAt time.Time
}

type billingSettlementCache struct {
	entry atomic.Pointer[billingSettlementCacheEntry]
	// An in-flight read cannot overwrite the snapshot from a newer local save.
	mu sync.Mutex
}

type billingSettlementSettingsWriter interface {
	SetBillingSettlement(ctx context.Context, value string, currency string) error
}

func (c BillingSettlementConfig) validate() error {
	if c.Currency != "USD" && c.Currency != "CNY" {
		return infraerrors.BadRequest("INVALID_BILLING_SETTLEMENT_CURRENCY", "billing settlement currency must be USD or CNY")
	}
	if c.USDToCNYRate == 0 {
		if c.Currency == "CNY" {
			return infraerrors.BadRequest("BILLING_EXCHANGE_RATE_REQUIRED", "CNY settlement requires a positive USD to CNY rate")
		}
		return nil
	}
	if !(c.USDToCNYRate >= minBillingUSDToCNYRate && c.USDToCNYRate <= maxBillingUSDToCNYRate) {
		return infraerrors.BadRequest("INVALID_BILLING_EXCHANGE_RATE", "billing exchange rate must be between 0.000001 and 1000000")
	}
	return nil
}

// GetBillingSettlement reads the effective configuration for request billing.
// After a successful read it keeps the last valid configuration during a store
// outage, since reverting to USD would silently change the amount debited.
func (s *SettingService) GetBillingSettlement(ctx context.Context) BillingSettlementConfig {
	if s == nil || s.settingRepo == nil {
		return BillingSettlementConfig{Currency: "USD"}
	}
	if cached := s.billingSettlement.entry.Load(); cached != nil && time.Now().Before(cached.expiresAt) {
		return cached.config
	}
	cfg, _ := s.refreshBillingSettlement(context.WithoutCancel(ctx), false)
	return cfg
}

// ReadBillingSettlement reads the authoritative configuration for management and
// startup. A storage failure must not look like an unconfigured installation.
func (s *SettingService) ReadBillingSettlement(ctx context.Context) (BillingSettlementConfig, error) {
	return s.refreshBillingSettlement(ctx, true)
}

func (s *SettingService) refreshBillingSettlement(ctx context.Context, force bool) (BillingSettlementConfig, error) {
	cache := &s.billingSettlement
	cache.mu.Lock()
	cached := cache.entry.Load()
	if !force && cached != nil && time.Now().Before(cached.expiresAt) {
		cache.mu.Unlock()
		return cached.config, nil
	}
	dbCtx, cancel := context.WithTimeout(ctx, billingSettlementDBTimeout)
	cfg, err := s.loadBillingSettlement(dbCtx)
	cancel()
	if err != nil {
		if !force {
			if cached != nil {
				cfg = cached.config
			}
			cache.entry.Store(&billingSettlementCacheEntry{config: cfg, expiresAt: time.Now().Add(billingSettlementRetryTTL)})
			slog.Warn("billing settlement refresh failed", "error", err, "using_currency", cfg.Currency)
		}
		cache.mu.Unlock()
		return cfg, err
	}
	cache.entry.Store(&billingSettlementCacheEntry{config: cfg, expiresAt: time.Now().Add(billingSettlementCacheTTL)})
	cache.mu.Unlock()
	if cached != nil && cached.config.Currency != cfg.Currency && s.onUpdate != nil {
		s.onUpdate()
	}
	return cfg, nil
}

func (s *SettingService) loadBillingSettlement(ctx context.Context) (BillingSettlementConfig, error) {
	legacy := BillingSettlementConfig{Currency: "USD"}
	values, err := s.settingRepo.GetMultiple(ctx, []string{SettingKeyBillingSettlement})
	if err != nil {
		return legacy, fmt.Errorf("read billing settlement: %w", err)
	}
	raw, configured := values[SettingKeyBillingSettlement]
	if !configured {
		return legacy, nil
	}
	var stored BillingSettlementConfig
	if err := json.Unmarshal([]byte(raw), &stored); err != nil {
		return legacy, fmt.Errorf("decode billing settlement: %w", err)
	}
	if err := stored.validate(); err != nil {
		return legacy, fmt.Errorf("invalid stored billing settlement: %v", err)
	}
	return stored, nil
}

// UpdateBillingSettlement saves the complete configuration without writing any
// unrelated settings or wallet amounts, and publishes it after a successful write.
func (s *SettingService) UpdateBillingSettlement(ctx context.Context, cfg BillingSettlementConfig) error {
	if err := cfg.validate(); err != nil {
		return err
	}
	raw, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	cache := &s.billingSettlement
	cache.mu.Lock()
	dbCtx, cancel := context.WithTimeout(ctx, billingSettlementDBTimeout)
	if writer, ok := s.settingRepo.(billingSettlementSettingsWriter); ok {
		err = writer.SetBillingSettlement(dbCtx, string(raw), cfg.Currency)
	} else {
		err = s.settingRepo.SetMultiple(dbCtx, map[string]string{SettingKeyBillingSettlement: string(raw)})
	}
	cancel()
	if err == nil {
		cache.entry.Store(&billingSettlementCacheEntry{config: cfg, expiresAt: time.Now().Add(billingSettlementCacheTTL)})
	}
	cache.mu.Unlock()
	if err != nil {
		return fmt.Errorf("save billing settlement: %w", err)
	}
	if s.onUpdate != nil {
		s.onUpdate()
	}
	return nil
}

// ProvideBillingService validates the configured denomination and attaches its runtime reader.
func ProvideBillingService(cfg *config.Config, pricing *PricingService, settings *SettingService) (*BillingService, error) {
	// Validate persisted billing units before accepting any metered requests.
	if _, err := settings.ReadBillingSettlement(context.Background()); err != nil {
		return nil, err
	}
	svc := NewBillingService(cfg, pricing)
	svc.SetBillingSettlementProvider(settings)
	return svc, nil
}
