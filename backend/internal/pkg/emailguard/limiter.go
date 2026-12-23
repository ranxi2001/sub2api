package emailguard

import (
	"context"
	_ "embed"
	"errors"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

//go:embed email_code_limit.lua
var emailCodeLimitLua string

var emailCodeLimitScript = redis.NewScript(emailCodeLimitLua)

const (
	emailCodePrefix = "email_code:{protection}:"
	Registration    = "registration"
	OAuth           = "oauth"
	Recovery        = "recovery"
	TOTP            = "totp"
	// A queued task must start before its reservation expires. This is independent
	// of the resend countdown, which starts when the worker claims the task.
	queueHold = 5 * time.Minute
)

type Origin struct {
	IP, Mailbox, User, Session, Purpose string
	Queued                              bool
}

type Decision struct {
	Reason    string
	Degraded  bool
	Countdown int
	Pending   *Reservation
}

// Reservation never holds a request context or an unredacted identity.
type Reservation struct {
	client     *redis.Client
	key, owner string
	cooldown   time.Duration
}

// Claim fences delayed, duplicated or superseded tasks across workers and nodes.
// WATCH is available even when the server disables scripting.
func (r *Reservation) Claim(ctx context.Context) error {
	return r.client.Watch(ctx, func(tx *redis.Tx) error {
		value, err := tx.Get(ctx, r.key).Result()
		if err != nil {
			return err
		}
		if value != r.owner {
			return errors.New("email reservation superseded")
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			pipe.Set(ctx, r.key, "claimed", r.cooldown)
			return nil
		})
		return err
	}, r.key)
}

type Limiter struct{ client *redis.Client }

func New(client *redis.Client) *Limiter { return &Limiter{client: client} }

// Keep recovery and TOTP mailbox state private from less trusted flows.
// Source and total site budgets remain common across all purposes.
func (o Origin) keys() []string {
	pool, inbox, actor := o.Purpose, o.Mailbox, o.User
	switch o.Purpose {
	case OAuth:
		pool = Registration
		actor = "pending:" + o.Session
	case Recovery, TOTP:
		inbox = o.Purpose + ":" + inbox
	}
	return []string{
		emailCodePrefix + "cooldown:" + inbox, emailCodePrefix + "mailbox:" + inbox,
		emailCodePrefix + "ip:" + o.IP, emailCodePrefix + "ip_targets:" + o.IP,
		emailCodePrefix + "user:" + actor, emailCodePrefix + "user_targets:" + actor, emailCodePrefix + "block:" + actor,
		emailCodePrefix + "shared", emailCodePrefix + "reserve:" + pool,
		emailCodePrefix + "stats:" + time.Now().UTC().Format("20060102"),
	}
}

func (l *Limiter) EmailCodeCooldown(ctx context.Context, o Origin) time.Duration {
	if l == nil || l.client == nil {
		return 0
	}
	ttl, err := l.client.PTTL(ctx, o.keys()[0]).Result()
	if err != nil || ttl <= 0 {
		return 0
	}
	return ttl
}

func (l *Limiter) ReserveEmailCode(ctx context.Context, p Policy, o Origin) Decision {
	if o.IP == "" || o.Mailbox == "" || (o.Purpose == OAuth && o.Session == "") {
		return Decision{Reason: "invalid_origin"}
	}
	if l.client == nil {
		return Decision{Reason: "unavailable", Degraded: true}
	}
	if o.Purpose == OAuth {
		p.UserMax = min(p.UserMax, p.IPMax)
		p.UserDistinctMax = min(p.UserDistinctMax, p.IPDistinctMax)
	}
	hasActor := o.User != "" || o.Purpose == OAuth
	keys := o.keys()
	id := uuid.NewString()
	cooldown := time.Duration(p.CooldownSeconds) * time.Second
	hold := cooldown
	if o.Queued {
		hold = queueHold
	}
	limited, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	result, err := emailCodeLimitScript.Run(limited, l.client, keys,
		id, o.Mailbox, hasActor, o.Purpose, p.WindowMinutes*60000, p.IPMax, p.UserMax, p.EmailMax,
		p.IPDistinctMax, p.UserDistinctMax, hold.Milliseconds(), p.UserBlockMinutes*60000, p.SharedPerMinute, p.ReservePerMinute).Text()
	d := Decision{Reason: result, Countdown: p.CooldownSeconds}
	if err != nil {
		d.Degraded = true
		d.Reason = l.emergencyReserve(ctx, keys, id, o, p, hasActor, hold)
	}
	if d.Reason == "cooldown" {
		if ttl := l.EmailCodeCooldown(ctx, o); ttl > 0 {
			d.Countdown = int((ttl + time.Second - 1) / time.Second)
		}
	}
	if o.Queued && (d.Reason == "allowed" || d.Reason == "reserved") {
		if d.Reason == "reserved" {
			id += ":reserved"
		}
		d.Pending = &Reservation{client: l.client, key: keys[0], owner: id, cooldown: cooldown}
	}
	return d
}

// On an ambiguous script result use the same Redis state, including the nonce.
// No new local budget is minted on outages, process restarts or recovery. An
// unavailable store cannot safely persist the verification code either.
func (l *Limiter) emergencyReserve(parent context.Context, keys []string, id string, o Origin, p Policy, hasActor bool, hold time.Duration) string {
	ctx, cancel := context.WithTimeout(parent, time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return "unavailable"
	}
	var reason string
	err := l.client.Watch(ctx, func(tx *redis.Tx) error {
		prior, err := tx.Get(ctx, keys[0]).Result()
		if err != nil && !errors.Is(err, redis.Nil) {
			return err
		}
		if err == nil {
			switch prior {
			case id:
				reason = "allowed"
			case id + ":reserved":
				reason = "reserved"
			default:
				reason = "cooldown"
			}
			return nil
		}
		// Stricter during script outages: only a cold source, actor and inbox.
		end := 4
		if hasActor {
			end = 7
		}
		count, err := tx.Exists(ctx, keys[1:end]...).Result()
		if err != nil {
			return err
		}
		if count != 0 {
			reason = "emergency_rate"
			return nil
		}
		now, err := tx.Time(ctx).Result()
		if err != nil {
			return err
		}
		since := "(" + strconv.FormatInt(now.Add(-time.Minute).UnixMilli(), 10)
		n, err := tx.ZCount(ctx, keys[7], since, "+inf").Result()
		if err != nil {
			return err
		}
		bucket, owner := keys[7], id
		reason = "allowed"
		if n >= int64(min(5, p.SharedPerMinute)) {
			used, err := tx.ZCount(ctx, keys[8], since, "+inf").Result()
			if err != nil {
				return err
			}
			if used > 0 {
				reason = "site_burst"
				return nil
			}
			reason, bucket, owner = "reserved", keys[8], id+":reserved"
		}
		_, err = tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			charge := func(key, member string, ttl time.Duration) {
				pipe.ZAdd(ctx, key, redis.Z{Member: member, Score: float64(now.UnixMilli())})
				pipe.PExpire(ctx, key, ttl)
			}
			pipe.Set(ctx, keys[0], owner, hold)
			window := time.Duration(p.WindowMinutes) * time.Minute
			charge(keys[1], id, window)
			charge(keys[2], id, window)
			charge(keys[3], o.Mailbox, window)
			if hasActor {
				charge(keys[4], id, window)
				charge(keys[5], o.Mailbox, window)
			}
			pipe.ZRemRangeByScore(ctx, bucket, "-inf", since[1:])
			charge(bucket, id, time.Minute)
			return nil
		})
		return err
	}, keys[:9]...)
	if err != nil {
		return "unavailable"
	}
	return reason
}
