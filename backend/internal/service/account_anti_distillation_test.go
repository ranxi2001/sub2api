package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type accountProtectionAccounts struct {
	AccountRepository
	accounts map[int64]*Account
}

func (r *accountProtectionAccounts) GetByID(_ context.Context, id int64) (*Account, error) {
	account := r.accounts[id]
	if account == nil {
		return nil, ErrAccountNotFound
	}
	return account, nil
}

type accountProtectionObservation struct {
	scope     AccountAntiDistillationScope
	requestID string
	zero      bool
	pause     time.Duration
	startedAt time.Time
}

type accountProtectionCacheFake struct {
	observations []accountProtectionObservation
	remaining    map[AccountAntiDistillationScope]time.Duration
}

func (f *accountProtectionCacheFake) PauseRemaining(_ context.Context, scope AccountAntiDistillationScope) (time.Duration, error) {
	return f.remaining[scope], nil
}

func (f *accountProtectionCacheFake) Observe(_ context.Context, scope AccountAntiDistillationScope, requestID string, zero bool, pause time.Duration, startedAt time.Time) (bool, time.Time, error) {
	f.observations = append(f.observations, accountProtectionObservation{
		scope: scope, requestID: requestID, zero: zero, pause: pause, startedAt: startedAt,
	})
	return false, time.Time{}, nil
}

func TestAccountAntiDistillationServiceConfigAndObservation(t *testing.T) {
	settings := &antiDistillationSettings{values: make(map[string]string)}
	accounts := &accountProtectionAccounts{accounts: map[int64]*Account{
		41: {ID: 41, Platform: PlatformOpenAI},
		42: {ID: 42, Platform: PlatformOpenAI},
	}}
	cache := &accountProtectionCacheFake{remaining: make(map[AccountAntiDistillationScope]time.Duration)}
	protection := NewAccountAntiDistillationService(settings, accounts, cache)

	defaultConfig, err := protection.GetConfig(context.Background(), 41)
	require.NoError(t, err)
	require.Equal(t, DefaultAccountAntiDistillationConfig(), *defaultConfig)
	require.NoError(t, protection.SaveConfig(context.Background(), 41, AccountAntiDistillationConfig{Enabled: true, PauseMinutes: 7}))
	protection.Observe(context.Background(), 7, 41, "requested-model", "request-a", 0, time.Unix(100, 0))
	protection.Observe(context.Background(), 7, 42, "requested-model", "request-b", 3, time.Unix(101, 0))
	require.Len(t, cache.observations, 1)
	require.Equal(t, AccountAntiDistillationScope{UserID: 7, AccountID: 41, Model: "requested-model"}, cache.observations[0].scope)
	require.True(t, cache.observations[0].zero)
	require.Equal(t, 7*time.Minute, cache.observations[0].pause)
}

func TestAccountAntiDistillationPauseEligibilityIsAccountScoped(t *testing.T) {
	scopeA := AccountAntiDistillationScope{UserID: 7, AccountID: 41, Model: "requested-model"}
	scopeB := AccountAntiDistillationScope{UserID: 7, AccountID: 42, Model: "requested-model"}
	paused := map[int64]bool{41: true}
	ctx := WithRequestStreamMode(context.Background(), RequestStreamModeNonStream)
	ctx = WithGroupAntiDistillationModel(ctx, "requested-model")
	ctx = WithAccountAntiDistillationPauseCheck(ctx, func(_ context.Context, accountID int64, model string) (time.Duration, error) {
		require.Equal(t, "requested-model", model)
		if paused[accountID] {
			return time.Minute, nil
		}
		return 0, nil
	})
	tests := []struct {
		name      string
		accountID int64
		want      bool
	}{
		{name: "paused account excluded", accountID: scopeA.AccountID, want: false},
		{name: "peer account remains eligible", accountID: scopeB.AccountID, want: true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			require.Equal(t, test.want, AccountEligibleForRequest(ctx, &Account{ID: test.accountID, Platform: PlatformOpenAI}))
		})
	}
	streamCtx := WithRequestStreamMode(ctx, RequestStreamModeStream)
	require.True(t, AccountEligibleForRequest(streamCtx, &Account{ID: scopeA.AccountID, Platform: PlatformOpenAI}), "stream requests ignore account pauses")
	unknownCtx := WithRequestStreamMode(context.Background(), RequestStreamModeUnknown)
	require.True(t, AccountEligibleForRequest(unknownCtx, &Account{ID: scopeA.AccountID, Platform: PlatformOpenAI}), "unknown mode preserves existing selection")
}
