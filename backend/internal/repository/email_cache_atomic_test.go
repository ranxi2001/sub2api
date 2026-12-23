package repository

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/alicebob/miniredis/v2"
	"github.com/alicebob/miniredis/v2/server"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func newMiniredisEmailCache(t *testing.T) (service.EmailCache, *miniredis.Miniredis, *redis.Client) {
	t.Helper()
	mr := miniredis.RunT(t)
	rdb := redis.NewClient(&redis.Options{Addr: mr.Addr()})
	t.Cleanup(func() { _ = rdb.Close() })
	return NewEmailCache(rdb), mr, rdb
}

func TestEmailCache_WithoutScriptsCanVerifyAndConsumeOnce(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	mr.Server().SetPreHook(func(peer *server.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "EVAL") || strings.EqualFold(cmd, "EVALSHA") {
			peer.WriteError("NOPERM scripts unavailable")
			return true
		}
		return false
	})
	ctx := context.Background()
	email := "owner@example.org"
	svc := service.NewEmailService(nil, cache)
	data := &service.VerificationCodeData{Code: "314159", CreatedAt: time.Now()}
	require.NoError(t, cache.SetVerificationCode(ctx, email, data, time.Minute))
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "wrong"), service.ErrInvalidVerifyCode)
	require.Positive(t, mr.TTL(verifyCodeKey(email)+attemptsKeySuffix))
	require.NoError(t, svc.VerifyCode(ctx, email, data.Code))
	require.ErrorIs(t, svc.VerifyCode(ctx, email, data.Code), service.ErrInvalidVerifyCode)
	require.NoError(t, cache.SetNotifyVerifyCode(ctx, email, data, time.Minute))
	n, err := cache.IncrNotifyVerifyCodeAttempts(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	token, err := svc.GeneratePasswordResetToken()
	require.NoError(t, err)
	digest := sha256.Sum256([]byte(token))
	require.NoError(t, cache.SetPasswordResetToken(ctx, email, &service.PasswordResetTokenData{Token: hex.EncodeToString(digest[:])}, time.Minute))
	var success atomic.Int32
	var group sync.WaitGroup
	for range 12 {
		group.Add(1)
		go func() {
			defer group.Done()
			if svc.ConsumePasswordResetToken(ctx, email, token) == nil {
				success.Add(1)
			}
		}()
	}
	group.Wait()
	require.EqualValues(t, 1, success.Load())
}

func TestEmailCache_ConcurrentWrongCodesCannotExceedAttemptCap(t *testing.T) {
	cache, _, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "user@example.com"

	svc := service.NewEmailService(nil, cache)
	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{
		Code:      "123456",
		CreatedAt: time.Now(),
		ExpiresAt: time.Now().Add(15 * time.Minute),
	}, 15*time.Minute))

	const workers = 50
	var invalid, maxed atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			err := svc.VerifyCode(ctx, email, "000000")
			switch {
			case errors.Is(err, service.ErrInvalidVerifyCode):
				invalid.Add(1)
			case errors.Is(err, service.ErrVerifyCodeMaxAttempts):
				maxed.Add(1)
			default:
				t.Errorf("unexpected result: %v", err)
			}
		}()
	}
	wg.Wait()

	// Only attempts 1..4 may return "invalid"; every other guess is rejected by the cap.
	require.LessOrEqual(t, int(invalid.Load()), 4)
	require.Equal(t, workers, int(invalid.Load()+maxed.Load()))

	// Even the correct code is now rejected.
	require.ErrorIs(t, svc.VerifyCode(ctx, email, "123456"), service.ErrVerifyCodeMaxAttempts)

	data, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.GreaterOrEqual(t, data.Attempts, 5)
}

func TestEmailCache_AttemptsResetOnNewCodeAndTTLFollowsCode(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "User@Example.com"

	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: "1"}, time.Minute))
	n, err := cache.IncrVerificationCodeAttempts(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Greater(t, mr.TTL(verifyCodeKey(email)+attemptsKeySuffix), time.Duration(0))

	require.NoError(t, cache.SetVerificationCode(ctx, email, &service.VerificationCodeData{Code: "2"}, time.Minute))
	data, err := cache.GetVerificationCode(ctx, email)
	require.NoError(t, err)
	require.Equal(t, 0, data.Attempts)

	require.NoError(t, cache.DeleteVerificationCode(ctx, email))
	_, err = cache.IncrVerificationCodeAttempts(ctx, email)
	require.Error(t, err)
	require.False(t, mr.Exists(verifyCodeKey(email)+attemptsKeySuffix))
}

func TestEmailCache_PasswordResetTokenHashedAndSingleUse(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "reset@example.com"

	svc := service.NewEmailService(nil, cache)

	// Seed the token the same way SendPasswordResetEmail does (hash only).
	token, err := svc.GeneratePasswordResetToken()
	require.NoError(t, err)
	sum := sha256.Sum256([]byte(token))
	require.NoError(t, cache.SetPasswordResetToken(ctx, email, &service.PasswordResetTokenData{
		Token: hex.EncodeToString(sum[:]), CreatedAt: time.Now(),
	}, 30*time.Minute))

	raw, err := mr.Get(passwordResetKey(email))
	require.NoError(t, err)
	require.False(t, strings.Contains(raw, token), "plaintext token must not be stored")

	require.NoError(t, svc.VerifyPasswordResetToken(ctx, email, token))
	require.ErrorIs(t, svc.ConsumePasswordResetToken(ctx, email, "wrong"), service.ErrInvalidResetToken)

	const workers = 30
	var ok atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if svc.ConsumePasswordResetToken(ctx, email, token) == nil {
				ok.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Equal(t, int32(1), ok.Load())
	require.False(t, mr.Exists(passwordResetKey(email)))
}

func TestEmailCache_ConsumePasswordResetTokenMismatchKeepsToken(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	email := "keep@example.com"
	require.NoError(t, cache.SetPasswordResetToken(ctx, email, &service.PasswordResetTokenData{Token: "abc"}, time.Minute))

	ok, err := cache.ConsumePasswordResetToken(ctx, email, "xyz")
	require.NoError(t, err)
	require.False(t, ok)
	require.True(t, mr.Exists(passwordResetKey(email)))

	ok, err = cache.ConsumePasswordResetToken(ctx, email, "abc")
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = cache.ConsumePasswordResetToken(ctx, email, "abc")
	require.NoError(t, err)
	require.False(t, ok)
}

func TestEmailCache_NotifyFailedReplacementRestoresPreviousState(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	ctx := context.Background()
	now := time.Now().UTC()
	mr.SetTime(now)
	w := service.NotifyCodeWrite{
		UserID: 73, Email: "recipient@example.org", Window: 10 * time.Minute, Limit: 5, Cooldown: time.Minute, TTL: 15 * time.Minute,
		Data: service.VerificationCodeData{Code: "111111", CreatedAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(15 * time.Minute)},
	}
	_, err := cache.PrepareNotifyCode(ctx, w)
	require.NoError(t, err)
	_, err = cache.IncrNotifyVerifyCodeAttempts(ctx, w.Email)
	require.NoError(t, err)
	advance := func(d time.Duration) { now = now.Add(d); mr.SetTime(now); mr.FastForward(d) }
	advance(2 * time.Minute)
	w.Data.Code = "222222"
	w.Data.CreatedAt = now
	undo, err := cache.PrepareNotifyCode(ctx, w)
	require.NoError(t, err)
	advance(3 * time.Second)
	require.NoError(t, undo(ctx))
	previous, err := cache.GetNotifyVerifyCode(ctx, w.Email)
	require.NoError(t, err)
	require.Equal(t, "111111", previous.Code)
	require.Equal(t, 1, previous.Attempts)
	require.Equal(t, 13*time.Minute-3*time.Second, mr.TTL(notifyVerifyKey(w.Email)))
	require.Equal(t, 13*time.Minute-3*time.Second, mr.TTL(notifyVerifyKey(w.Email)+attemptsKeySuffix))
	require.Equal(t, 8*time.Minute-3*time.Second, mr.TTL(notifyCodeUserRateKey(w.UserID)))
	n, err := cache.GetNotifyCodeUserRate(ctx, w.UserID)
	require.NoError(t, err)
	require.EqualValues(t, 1, n)

	// A later successful reservation for another address keeps its own expiry.
	undo, err = cache.PrepareNotifyCode(ctx, w)
	require.NoError(t, err)
	advance(time.Second)
	w.Email = "second@example.org"
	_, err = cache.PrepareNotifyCode(ctx, w)
	require.NoError(t, err)
	require.NoError(t, undo(ctx))
	require.Equal(t, w.Window, mr.TTL(notifyCodeUserRateKey(w.UserID)))
	n, err = cache.GetNotifyCodeUserRate(ctx, w.UserID)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}

func TestEmailCache_WithoutScriptsConcurrentAttemptCap(t *testing.T) {
	cache, mr, _ := newMiniredisEmailCache(t)
	mr.Server().SetPreHook(func(peer *server.Peer, cmd string, _ ...string) bool {
		if strings.EqualFold(cmd, "EVAL") || strings.EqualFold(cmd, "EVALSHA") {
			peer.WriteError("ERR unknown command 'eval'")
			return true
		}
		return false
	})
	ctx := context.Background()
	const address = "team@example.org"
	require.NoError(t, cache.SetVerificationCode(ctx, address, &service.VerificationCodeData{Code: "133751"}, time.Minute))
	svc := service.NewEmailService(nil, cache)
	var wrong atomic.Int32
	var wg sync.WaitGroup
	for range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if errors.Is(svc.VerifyCode(ctx, address, "wrong"), service.ErrInvalidVerifyCode) {
				wrong.Add(1)
			}
		}()
	}
	wg.Wait()
	require.LessOrEqual(t, wrong.Load(), int32(4))
	require.ErrorIs(t, svc.VerifyCode(ctx, address, "133751"), service.ErrVerifyCodeMaxAttempts)
}

func TestEmailCache_ConcurrentFailuresRestoreAccountDeadline(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		name := "in-order"
		if reverse {
			name = "reverse"
		}
		t.Run(name, func(t *testing.T) {
			cache, mr, _ := newMiniredisEmailCache(t)
			now := time.Now().UTC()
			mr.SetTime(now)
			advance := func(d time.Duration) { now = now.Add(d); mr.SetTime(now); mr.FastForward(d) }
			const uid = 64
			ctx := context.Background()
			prepare := func(email string) func(context.Context) error {
				undo, err := cache.PrepareNotifyCode(ctx, service.NotifyCodeWrite{
					UserID: uid, Email: email, Window: 10 * time.Minute, Limit: 5, Cooldown: time.Minute, TTL: 15 * time.Minute,
					Data: service.VerificationCodeData{Code: "427196", CreatedAt: now, ExpiresAt: now.Add(15 * time.Minute)},
				})
				require.NoError(t, err)
				return undo
			}
			prepare("ok@example.org")
			advance(2 * time.Minute)
			a := prepare("a@example.org")
			advance(time.Minute)
			b := prepare("b@example.org")
			if reverse {
				a, b = b, a
			}
			require.NoError(t, a(ctx))
			advance(2 * time.Second)
			require.NoError(t, b(ctx))
			n, err := cache.GetNotifyCodeUserRate(ctx, uid)
			require.NoError(t, err)
			require.EqualValues(t, 1, n)
			require.Equal(t, 7*time.Minute-2*time.Second, mr.TTL(notifyCodeUserRateKey(uid)))
			require.Equal(t, mr.TTL(notifyCodeUserRateKey(uid)), mr.TTL(notifyCodeUserRateKey(uid)+":charges"))
		})
	}
}
