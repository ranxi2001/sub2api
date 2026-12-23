package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// A replacement can fail after the new code has been saved. Keep the previous
// code and attempts only for this call, with their original Redis deadlines.
type notifySnapshot struct {
	raw   string
	until time.Time
}

func readNotifySnapshot(ctx context.Context, tx *redis.Tx, key string, now time.Time) (notifySnapshot, error) {
	value, err := tx.Get(ctx, key).Result()
	if errors.Is(err, redis.Nil) {
		return notifySnapshot{}, nil
	}
	if err != nil {
		return notifySnapshot{}, err
	}
	ttl, err := tx.PTTL(ctx, key).Result()
	if err != nil {
		return notifySnapshot{}, err
	}
	return notifySnapshot{value, now.Add(ttl)}, nil
}

func (v notifySnapshot) restore(ctx context.Context, pipe redis.Pipeliner, key string, now time.Time) {
	if ttl := v.until.Sub(now); v.raw != "" && ttl >= time.Millisecond {
		pipe.Set(ctx, key, v.raw, ttl)
	} else {
		pipe.Del(ctx, key)
	}
}

// Retain the pre-existing keys. The code and the account quota must both be
// written before SMTP/API delivery starts, even with the optional guard off.
func (c *emailCache) PrepareNotifyCode(ctx context.Context, w service.NotifyCodeWrite) (func(context.Context) error, error) {
	code, rate := notifyVerifyKey(w.Email), notifyCodeUserRateKey(w.UserID)
	attempts, latest := code+attemptsKeySuffix, rate+":latest"
	keys := []string{code, rate, attempts, latest}
	owner := uuid.NewString()
	raw, err := json.Marshal(w.Data)
	if err != nil {
		return nil, err
	}
	var oldCode, oldAttempts, oldCount, oldOwner notifySnapshot
	err = c.watchNotify(ctx, keys, func(tx *redis.Tx) error {
		now, err := tx.Time(ctx).Result()
		if err != nil {
			return err
		}
		for key, dst := range map[string]*notifySnapshot{code: &oldCode, attempts: &oldAttempts, rate: &oldCount, latest: &oldOwner} {
			*dst, err = readNotifySnapshot(ctx, tx, key, now)
			if err != nil {
				return err
			}
		}
		if oldCode.raw != "" {
			var prev service.VerificationCodeData
			if err := json.Unmarshal([]byte(oldCode.raw), &prev); err != nil {
				return err
			}
			if time.Since(prev.CreatedAt) < w.Cooldown {
				return service.ErrVerifyCodeTooFrequent
			}
		}
		n, err := tx.Get(ctx, rate).Int64()
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		if n >= w.Limit {
			return service.ErrNotifyCodeUserRateLimit
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, rate, n+1, w.Window)
			pipe.Set(ctx, latest, owner, w.Window)
			pipe.Set(ctx, code, raw, w.TTL)
			pipe.Del(ctx, attempts)
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}

	return func(cleanup context.Context) error {
		return c.watchNotify(cleanup, keys, func(tx *redis.Tx) error {
			current, err := tx.Get(cleanup, code).Result()
			if errors.Is(err, redis.Nil) {
				return nil
			}
			if err != nil {
				return err
			}
			if current != string(raw) {
				return nil
			}
			now, err := tx.Time(cleanup).Result()
			if err != nil {
				return err
			}
			last, err := tx.Get(cleanup, latest).Result()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			n, err := tx.Get(cleanup, rate).Int64()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			_, err = tx.TxPipelined(cleanup, func(pipe redis.Pipeliner) error {
				oldCode.restore(cleanup, pipe, code, now)
				oldAttempts.restore(cleanup, pipe, attempts, now)
				// Do not rewind the expiry of another successful request. Other
				// concurrent failures may already have refunded their own charge.
				if last == owner && n > 0 {
					if n > 1 && oldCount.until.After(now) {
						pipe.Set(cleanup, rate, n-1, oldCount.until.Sub(now))
						oldOwner.restore(cleanup, pipe, latest, now)
					} else {
						pipe.Del(cleanup, latest, rate)
					}
				} else if n > 0 {
					pipe.Decr(cleanup, rate)
				}
				return nil
			})
			return err
		})
	}, nil
}

func (c *emailCache) watchNotify(ctx context.Context, keys []string, fn func(*redis.Tx) error) error {
	for range 8 {
		err := c.rdb.Watch(ctx, fn, keys...)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return service.ErrNotifyCodeUserRateLimit
}
