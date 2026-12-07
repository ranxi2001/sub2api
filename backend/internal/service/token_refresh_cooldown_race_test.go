//go:build unit

package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"testing"
	"time"
)

type refreshCooldownRaceRepo struct {
	AccountRepository
	current     *Account
	beforeClear func()
}

func (r *refreshCooldownRaceRepo) ClearTempUnschedulableIfMatch(_ context.Context, id int64, until time.Time, reason string) (bool, error) {
	if r.beforeClear != nil {
		r.beforeClear()
	}
	if r.current.ID != id || r.current.TempUnschedulableUntil == nil || !r.current.TempUnschedulableUntil.Equal(until) || r.current.TempUnschedulableReason != reason {
		return false, nil
	}
	r.current.TempUnschedulableUntil = nil
	return true, nil
}
func TestRefreshCooldownPreservesConcurrentQuota(t *testing.T) {
	until := time.Now().Add(time.Hour)
	observed := &Account{ID: 7, Platform: PlatformGemini, TempUnschedulableUntil: &until, TempUnschedulableReason: "oauth unauthorized"}
	current := *observed
	cache := &tempUnschedCacheStub{lastState: &TempUnschedState{UntilUnix: until.Unix(), StatusCode: 401}}
	repo := &refreshCooldownRaceRepo{current: &current}
	repo.beforeClear = func() {
		current.TempUnschedulableReason = `{"status_code":429,"error_message":"oauth quota"}`
		cache.lastState = &TempUnschedState{UntilUnix: until.Unix() + 60, StatusCode: 429}
	}
	svc := &TokenRefreshService{accountRepo: repo, tempUnschedCache: cache}
	svc.clearRefreshedCredentialCooldown(context.Background(), observed)
	require.NotNil(t, current.TempUnschedulableUntil)
	require.Contains(t, current.TempUnschedulableReason, "429")
	require.Zero(t, cache.deleteCalls)
}
