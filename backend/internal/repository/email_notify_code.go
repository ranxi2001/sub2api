package repository

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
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

// Keep a deadline for each of the at most five live charges. Removing one
// cannot resurrect a failed sibling or extend the last successful expiry.
// Only reservation IDs and timestamps are stored here, never addresses.
type notifyLedger map[string]int64

func notifyCharges(ctx context.Context, tx *redis.Tx, rate, key string, now time.Time, limit int64) (notifyLedger, error) {
	n, err := tx.Get(ctx, rate).Int64()
	if errors.Is(err, redis.Nil) {
		return notifyLedger{}, nil
	}
	if err != nil {
		return nil, err
	}
	if n < 0 || n > limit {
		return nil, service.ErrNotifyCodeUserRateLimit
	}
	raw, err := tx.Get(ctx, key).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return nil, err
	}
	var ledger notifyLedger
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &ledger); err != nil {
			return nil, err
		}
		if ledger != nil && int64(len(ledger)) == n {
			return ledger, nil
		}
	}
	// Preserve counts created by older binaries until their original deadline.
	ttl, err := tx.PTTL(ctx, rate).Result()
	if err != nil {
		return nil, err
	}
	if ttl <= 0 && n > 0 {
		return nil, service.ErrNotifyCodeUserRateLimit
	}
	ledger = notifyLedger{}
	for i := range n {
		ledger[strconv.FormatInt(i, 10)] = now.Add(ttl).UnixMilli()
	}
	return ledger, nil
}

func (l notifyLedger) write(ctx context.Context, pipe redis.Pipeliner, rate, key string, now time.Time) error {
	var last int64
	for _, until := range l {
		last = max(last, until)
	}
	if last <= now.UnixMilli() {
		pipe.Del(ctx, rate, key)
		return nil
	}
	ttl := time.Duration(last-now.UnixMilli()) * time.Millisecond
	raw, err := json.Marshal(l)
	if err != nil {
		return err
	}
	pipe.Set(ctx, rate, len(l), ttl)
	pipe.Set(ctx, key, raw, ttl)
	return nil
}

// Retain the pre-existing keys. The code and the account quota must both be
// written before SMTP/API delivery starts, even with the optional guard off.
func (c *emailCache) PrepareNotifyCode(ctx context.Context, w service.NotifyCodeWrite) (func(context.Context) error, error) {
	code, rate := notifyVerifyKey(w.Email), notifyCodeUserRateKey(w.UserID)
	attempts, charges := code+attemptsKeySuffix, rate+":charges"
	keys := []string{code, rate, attempts, charges}
	owner := uuid.NewString()
	raw, err := json.Marshal(w.Data)
	if err != nil {
		return nil, err
	}
	var oldCode, oldAttempts notifySnapshot
	err = c.watchNotify(ctx, keys, func(tx *redis.Tx) error {
		now, err := tx.Time(ctx).Result()
		if err != nil {
			return err
		}
		for key, dst := range map[string]*notifySnapshot{code: &oldCode, attempts: &oldAttempts} {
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
		ledger, err := notifyCharges(ctx, tx, rate, charges, now, w.Limit)
		if err != nil {
			return err
		}
		if int64(len(ledger)) >= w.Limit {
			return service.ErrNotifyCodeUserRateLimit
		}
		ledger[owner] = now.Add(w.Window).UnixMilli()
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			if err := ledger.write(ctx, pipe, rate, charges, now); err != nil {
				return err
			}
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
			ledger, err := notifyCharges(cleanup, tx, rate, charges, now, w.Limit)
			if err != nil {
				return err
			}
			_, err = tx.TxPipelined(cleanup, func(pipe redis.Pipeliner) error {
				oldCode.restore(cleanup, pipe, code, now)
				oldAttempts.restore(cleanup, pipe, attempts, now)
				if _, ok := ledger[owner]; ok {
					delete(ledger, owner)
					return ledger.write(cleanup, pipe, rate, charges, now)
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
