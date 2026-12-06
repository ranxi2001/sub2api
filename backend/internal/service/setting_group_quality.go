package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

const groupQualityPolicyTTL = 5 * time.Second
const groupQualityPolicyReadTimeout = 50 * time.Millisecond

type cachedGroupQualityPolicy struct {
	enabled bool
	expires time.Time
}
type groupQualityPolicyCache struct {
	current atomic.Pointer[cachedGroupQualityPolicy]
	refresh sync.Mutex
}

// One fixed-size entry per SettingService. At most one bounded DB lookup per
// five seconds, including errors and the default-off case. Concurrent cold/stale
// callers return legacy immediately rather than queueing or spawning workers.
// The separate API-key provider observes admin saves within TTL + read timeout;
// this cache deliberately does not change the existing authorization switch.
func (s *SettingService) APIKeyGroupQualityRoutingEnabled(ctx context.Context) bool {
	if s == nil || s.settingRepo == nil {
		return false
	}
	cache := &s.groupQualityPolicyCache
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
	readCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), groupQualityPolicyReadTimeout)
	defer cancel()
	value, err := s.settingRepo.GetValue(readCtx, SettingKeyAPIKeyGroupQualityRoutingEnabled)
	enabled := err == nil && value == "true"
	cache.current.Store(&cachedGroupQualityPolicy{enabled: enabled, expires: time.Now().Add(groupQualityPolicyTTL)})
	return enabled
}
