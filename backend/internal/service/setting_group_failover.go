package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const SettingKeyAPIKeyGroupFailoverEnabled = "api_key_group_failover_enabled"

const groupFailoverPolicyTTL = 5 * time.Second
const groupFailoverPolicyReadTimeout = 50 * time.Millisecond

type cachedGroupFailoverPolicy struct {
	enabled bool
	expires time.Time
}

type groupFailoverPolicyCache struct {
	current atomic.Pointer[cachedGroupFailoverPolicy]
	refresh sync.Mutex
}

// APIKeyGroupFailoverEnabled enables restricted, pre-output HTTP Responses
// failover, including opt-in upstream replay. It never authorizes a group.
// Each service has one fixed-size cache entry, independent of quality routing.
// Missing/invalid values, read failures and competing refreshes fail closed.
// Admin changes propagate within the five-second TTL plus a bounded read.
func (s *SettingService) APIKeyGroupFailoverEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	cache := &s.groupFailoverPolicyCache
	now := time.Now()
	if current := cache.current.Load(); current != nil && now.Before(current.expires) {
		return current.enabled
	}
	if !cache.refresh.TryLock() {
		return false
	}
	defer cache.refresh.Unlock()
	if current := cache.current.Load(); current != nil && time.Now().Before(current.expires) {
		return current.enabled
	}
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), groupFailoverPolicyReadTimeout)
	defer cancel()
	value, err := s.settingRepo.GetValue(readCtx, SettingKeyAPIKeyGroupFailoverEnabled)
	enabled := err == nil && value == "true"
	cache.current.Store(&cachedGroupFailoverPolicy{enabled: enabled, expires: time.Now().Add(groupFailoverPolicyTTL)})
	return enabled
}
