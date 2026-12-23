//go:build integration

package repository

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type emailCodeTestPolicy struct{ service.SettingRepository }

func (emailCodeTestPolicy) GetValue(context.Context, string) (string, error) {
	return `{"enabled":true,"shared_per_minute":2,"reserve_per_minute":1}`, nil
}

// End the delivery path at the first cache write, before any provider lookup.
type emailCodeWriteProbe struct {
	service.EmailCache
	writes atomic.Int32
}

var errEmailCodeWriteProbe = errors.New("test stopped before delivery")

func (*emailCodeWriteProbe) GetVerificationCode(context.Context, string) (*service.VerificationCodeData, error) {
	return nil, nil
}

func (p *emailCodeWriteProbe) SetVerificationCode(context.Context, string, *service.VerificationCodeData, time.Duration) error {
	p.writes.Add(1)
	return errEmailCodeWriteProbe
}

func TestEmailCodeProtectionRedis(t *testing.T) {
	rdb := testRedis(t)
	first := &emailCodeWriteProbe{EmailCache: NewEmailCache(rdb)}
	second := &emailCodeWriteProbe{EmailCache: NewEmailCache(rdb)}
	instances := []*service.EmailService{
		service.NewEmailService(emailCodeTestPolicy{}, first),
		service.NewEmailService(emailCodeTestPolicy{}, second),
	}
	var wg sync.WaitGroup
	var degraded atomic.Bool
	outcomes := make(chan error, 24)
	for i := range cap(outcomes) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx := service.WithEmailCodeSource(context.Background(), fmt.Sprintf("192.0.2.%d", i+1), func(_, _, _ string, local bool) {
				if local {
					degraded.Store(true)
				}
			})
			outcomes <- instances[i%2].SendVerifyCode(ctx, fmt.Sprintf("recipient%d@example.org", i), "Example")
		}()
	}
	wg.Wait()
	close(outcomes)
	require.False(t, degraded.Load())
	require.EqualValues(t, 3, first.writes.Load()+second.writes.Load(), "shared and signup reserve cannot be oversubscribed")
	for err := range outcomes {
		if !errors.Is(err, errEmailCodeWriteProbe) {
			require.ErrorIs(t, err, service.ErrVerifyCodeTooFrequent)
		}
	}
}

func TestEmailCodeNotifyReservation(t *testing.T) {
	ctx := context.Background()
	client := testRedis(t)
	caches := []service.EmailCache{NewEmailCache(client), NewEmailCache(client)}
	const uid int64 = 51
	now := time.Now()
	write := service.NotifyCodeWrite{Email: "first@example.org", UserID: uid, TTL: 15 * time.Minute, Window: 10 * time.Minute, Cooldown: time.Minute, Limit: 5, Data: service.VerificationCodeData{CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)}}
	// A failed delivery must only cancel its own code and counter slot.
	rollback, err := caches[0].PrepareNotifyCode(ctx, write)
	require.NoError(t, err)
	require.NoError(t, rollback(ctx))
	count, err := caches[1].GetNotifyCodeUserRate(ctx, uid)
	require.NoError(t, err)
	require.Zero(t, count)
	write.Data.CreatedAt = now.Add(time.Second)
	_, err = caches[1].PrepareNotifyCode(ctx, write)
	require.NoError(t, err)
	require.NoError(t, rollback(ctx))
	_, err = caches[0].PrepareNotifyCode(ctx, write)
	require.ErrorIs(t, err, service.ErrVerifyCodeTooFrequent)
	// Four prior reservations, one final slot, many concurrent targets.
	for i := range 3 {
		write.Email = fmt.Sprintf("prior%d@example.org", i)
		_, err = caches[i%2].PrepareNotifyCode(ctx, write)
		require.NoError(t, err)
	}
	var wg sync.WaitGroup
	results := make(chan error, 20)
	for i := range cap(results) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			candidate := write
			candidate.Email = fmt.Sprintf("next%d@example.org", i)
			_, err := caches[i%2].PrepareNotifyCode(ctx, candidate)
			results <- err
		}()
	}
	wg.Wait()
	close(results)
	accepted := 0
	for err := range results {
		if err == nil {
			accepted++
		} else {
			require.ErrorIs(t, err, service.ErrNotifyCodeUserRateLimit)
		}
	}
	require.Equal(t, 1, accepted)
	count, err = caches[0].GetNotifyCodeUserRate(ctx, uid)
	require.NoError(t, err)
	require.EqualValues(t, 5, count)
}

func TestEmailCodeSettingsCAS(t *testing.T) {
	ctx := context.Background()
	repo := &settingRepository{client: testEntClient(t)}
	const key = service.SettingKeyEmailCodeProtection
	previous, err := repo.GetValue(ctx, key)
	missing := errors.Is(err, service.ErrSettingNotFound)
	if !missing {
		require.NoError(t, err)
	}
	other := fmt.Sprintf("mail-test-%d", time.Now().UnixNano())
	t.Cleanup(func() {
		_ = repo.Delete(ctx, other)
		if missing {
			_ = repo.Delete(ctx, key)
		} else {
			_ = repo.Set(ctx, key, previous)
		}
	})
	results := make(chan error, 2)
	for _, value := range []string{`{"enabled":true}`, `{"enabled":false}`} {
		go func() {
			results <- repo.CompareAndSetEmailCodeProtection(ctx, previous, map[string]string{key: value, other: value})
		}()
	}
	first, second := <-results, <-results
	if first != nil {
		first, second = second, first
	}
	require.NoError(t, first)
	require.ErrorIs(t, second, service.ErrEmailCodeProtectionChanged)
	updated, err := repo.GetValue(ctx, key)
	require.NoError(t, err)
	companion, err := repo.GetValue(ctx, other)
	require.NoError(t, err)
	require.Equal(t, updated, companion, "a stale policy must roll back the whole PUT")
}
