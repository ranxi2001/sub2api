package repository

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/redis/go-redis/v9"
)

// Keep the pre-existing key layout so verification and mixed-version reads
// continue to work. A code must be durably accepted before SMTP/API is called.
func (c *emailCache) PrepareNotifyCode(ctx context.Context, w service.NotifyCodeWrite) (func(context.Context) error, error) {
	code, rate := notifyVerifyKey(w.Email), notifyCodeUserRateKey(w.UserID)
	raw, err := json.Marshal(w.Data)
	if err != nil {
		return nil, err
	}
	err = c.watchNotify(ctx, code, rate, func(tx *redis.Tx) error {
		current, err := tx.Get(ctx, code).Bytes()
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		if err == nil {
			var prev service.VerificationCodeData
			if err := json.Unmarshal(current, &prev); err != nil {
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
			pipe.Set(ctx, code, raw, w.TTL)
			pipe.Del(ctx, code+attemptsKeySuffix)
			return nil
		})
		return err
	})
	if err != nil {
		return nil, err
	}

	return func(cleanup context.Context) error {
		return c.watchNotify(cleanup, code, rate, func(tx *redis.Tx) error {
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
			n, err := tx.Get(cleanup, rate).Int64()
			if err != nil && !errors.Is(err, redis.Nil) {
				return err
			}
			_, err = tx.TxPipelined(cleanup, func(pipe redis.Pipeliner) error {
				pipe.Del(cleanup, code, code+attemptsKeySuffix)
				if n > 0 {
					pipe.Decr(cleanup, rate)
				}
				return nil
			})
			return err
		})
	}, nil
}

func (c *emailCache) watchNotify(ctx context.Context, code, rate string, fn func(*redis.Tx) error) error {
	for range 8 {
		err := c.rdb.Watch(ctx, fn, code, rate)
		if !errors.Is(err, redis.TxFailedErr) {
			return err
		}
	}
	return service.ErrNotifyCodeUserRateLimit
}
