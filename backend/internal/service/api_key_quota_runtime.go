package service

import (
	"context"
	"log/slog"
	"math"
	"strconv"
	"sync"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/logger"
	"github.com/google/uuid"
)

// The shared auth cache contains policy, not the current reservation total.
// Copy before overlaying per-request data, including epoch zero.
func (s *APIKeyService) liveQuota(ctx context.Context, k *APIKey, err error) (*APIKey, error) {
	if err != nil || k == nil || k.ID <= 0 || s.localAuth != nil || k.QuotaEpoch != nil {
		return k, err
	}
	if repo, ok := s.apiKeyRepo.(interface {
		LiveQuota(context.Context, *APIKey) error
	}); ok {
		copy := *k
		if err = repo.LiveQuota(ctx, &copy); err != nil {
			return nil, err
		}
		return &copy, nil
	}
	return k, nil
}

func quotaEpochScope(k *APIKey) string {
	scope := inflightAPIKeyScope(k.ID)
	if k.QuotaEpoch != nil && *k.QuotaEpoch > 0 {
		scope += ":" + strconv.FormatInt(*k.QuotaEpoch, 10)
	}
	return scope
}

// Reuse the billing reference count, so returning from a streaming handler
// cannot release the reservation while its settlement task is still queued.
func (s *BillingCacheService) ReserveGatewayQuota(ctx context.Context, k *APIKey, sub *UserSubscription, amount float64) (*InflightReservation, error) {
	res, err := s.ReserveInflight(ctx, k.User, k.Group, sub, amount)
	if err != nil || k.Quota <= 0 || k.QuotaEpoch == nil || TeamRequestFromContext(ctx).Personal() {
		return res, err
	}
	store, ok := s.apiKeyRateLimitLoader.(interface {
		ReserveGatewayQuota(context.Context, int64, int64, string, float64, int) error
		ReleaseGatewayQuota(context.Context, string) error
		RenewGatewayQuota(context.Context, string, int) error
	})
	if !ok {
		res.Release()
		return nil, ErrBillingServiceUnavailable
	}
	if res == nil {
		res = &InflightReservation{requestID: uuid.NewString(), amount: amount, ttl: defaultInflightReservationTTL}
		res.refs.Store(1)
	}
	ref := res.requestID
	if err = store.ReserveGatewayQuota(ctx, k.ID, *k.QuotaEpoch, ref, math.Max(1e-8, QuantizeUsageBillingAmount(amount)), int(res.ttl/time.Second)); err != nil {
		res.Release()
		return nil, err
	}
	// Long streams may outlive the balance lease. Renew until the final
	// billing reference releases or the handler gives up metering.
	stop := make(chan struct{})
	res.stopQuota = func() { close(stop) }
	ttl := res.ttl
	go func() {
		tick := time.NewTicker(ttl / 3)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
				renew, cancel := context.WithTimeout(context.Background(), inflightReservationRenewTimeout)
				err := store.RenewGatewayQuota(renew, ref, int(ttl/time.Second))
				cancel()
				if err != nil {
					slog.Warn("quota lease renewal failed", "api_key_id", k.ID)
				}
			}
		}
	}()
	res.quotaRelease = func(ctx context.Context) {
		if err := store.ReleaseGatewayQuota(ctx, ref); err != nil {
			slog.Warn("quota reservation release deferred until expiry", "api_key_id", k.ID)
		}
	}
	return res, nil
}

type quotaWorkerGroupKey struct{}

func QuotaWorkerGroup(ctx context.Context) *sync.WaitGroup {
	wg, _ := ctx.Value(quotaWorkerGroupKey{}).(*sync.WaitGroup)
	return wg
}

func drainQuotaLedger(billing any, auth APIKeyAuthCacheInvalidator) {
	if l, ok := billing.(*upstreamUsageBillingLanes); ok {
		billing = l.DurableUsageBillingRepository
	}
	if l, ok := billing.(*durableUsageBillingLanes); ok {
		billing = l.DurableUsageBillingRepository
	}
	f, ok := billing.(interface {
		FlushAPIKeyQuotaDeltas(context.Context, APIKeyAuthCacheInvalidator) (int, error)
	})
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	for ctx.Err() == nil {
		n, err := f.FlushAPIKeyQuotaDeltas(ctx, auth)
		if err == nil && n == 0 {
			if pending, ok := billing.(interface {
				HasPendingQuota(context.Context) (bool, error)
			}); ok {
				more, check := pending.HasPendingQuota(ctx)
				if check != nil || more {
					time.Sleep(50 * time.Millisecond)
					continue
				}
			}
			return
		}
		if err != nil {
			time.Sleep(50 * time.Millisecond)
		}
	}
	logger.LegacyPrintf("usage_billing.quota", "quota shutdown timed out; pending receipts retained")
}
