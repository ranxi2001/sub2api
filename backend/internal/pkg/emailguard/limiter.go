package emailguard

import (
	"context"
	_ "embed"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

//go:embed email_code_limit.lua
var emailCodeLimitLua string

var emailCodeLimitScript = redis.NewScript(emailCodeLimitLua)

const emailCodePrefix = "email_code:{protection}:"

const (
	Registration = "registration"
	OAuth        = "oauth"
)

// Origin contains the hashed network and mailbox identities and an optional
// authenticated actor. The purpose is assigned by the server, never the caller.
type Origin struct{ IP, Mailbox, User, Purpose string }

// OAuth completion and public signup draw from the same registration pool.
func (o Origin) pool() string {
	if o.Purpose == OAuth {
		return Registration
	}
	return o.Purpose
}

type Limiter struct {
	client    *redis.Client
	mu        sync.Mutex
	emergency []emergencyAdmission
}

func New(client *redis.Client) *Limiter {
	return &Limiter{client: client}
}

// ReserveEmailCode returns the reason and whether local emergency limits applied.
func (l *Limiter) ReserveEmailCode(ctx context.Context, p Policy, o Origin) (string, bool) {
	if o.IP == "" || o.Mailbox == "" {
		return "invalid_origin", false
	}
	if l.client != nil {
		keys := []string{
			emailCodePrefix + "cooldown:" + o.Mailbox, emailCodePrefix + "mailbox:" + o.Mailbox,
			emailCodePrefix + "ip:" + o.IP, emailCodePrefix + "ip_targets:" + o.IP,
			emailCodePrefix + "user:" + o.User, emailCodePrefix + "user_targets:" + o.User, emailCodePrefix + "block:" + o.User,
			emailCodePrefix + "shared", emailCodePrefix + "reserve:" + o.pool(),
			emailCodePrefix + "stats:" + time.Now().UTC().Format("20060102"),
		}
		limited, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		reason, err := emailCodeLimitScript.Run(limited, l.client, keys,
			uuid.NewString(), o.Mailbox, o.User != "", o.Purpose,
			p.WindowMinutes*60000, p.IPMax, p.UserMax, p.EmailMax, p.IPDistinctMax, p.UserDistinctMax,
			p.CooldownSeconds*1000, p.UserBlockMinutes*60000, p.SharedPerMinute, p.ReservePerMinute).Text()
		if err == nil {
			return reason, false
		}
	}
	if ctx.Err() != nil {
		return "canceled", true
	}
	return l.emergencyReserve(p, o), true
}

type emergencyAdmission struct {
	Origin
	at       time.Time
	reserved bool
}

// A script outage must not introduce another hard Redis dependency. Use a
// stricter, per-process emergency budget. Store only admitted hashes/IDs, at
// most (5 shared + 5 reserved) * 60, even with unbounded source rotation.
func (l *Limiter) emergencyReserve(p Policy, o Origin) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	keep := time.Duration(max(p.WindowMinutes*60, p.CooldownSeconds)) * time.Second
	shared, reserved := 0, false
	for len(l.emergency) > 0 && now.Sub(l.emergency[0].at) >= keep {
		l.emergency = l.emergency[1:]
	}
	for _, v := range l.emergency {
		if v.Mailbox == o.Mailbox || v.IP == o.IP || (o.User != "" && v.User == o.User) {
			return "local_rate"
		}
		if now.Sub(v.at) < time.Minute {
			if !v.reserved {
				shared++
			} else if v.pool() == o.pool() {
				reserved = true
			}
		}
	}
	useReserve := shared >= min(5, p.SharedPerMinute)
	if useReserve && reserved {
		return "site_burst"
	}
	l.emergency = append(l.emergency, emergencyAdmission{o, now, useReserve})
	if useReserve {
		return "reserved"
	}
	return "allowed"
}
