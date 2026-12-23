package service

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

type emailCodeOrigin struct{ ip, mailbox, user, purpose string }

// OAuth completion and public signup draw from the same registration pool.
func (o emailCodeOrigin) pool() string {
	if o.purpose == emailOAuth {
		return emailRegistration
	}
	return o.purpose
}

type emailCodeLimiter struct {
	client    *redis.Client
	mu        sync.Mutex
	emergency []emergencyAdmission
}

func (l *emailCodeLimiter) reserve(ctx context.Context, p EmailCodeProtection, o emailCodeOrigin) (string, bool) {
	if o.ip == "" || o.mailbox == "" {
		return "invalid_origin", false
	}
	if l.client != nil {
		keys := []string{
			emailCodePrefix + "cooldown:" + o.mailbox, emailCodePrefix + "mailbox:" + o.mailbox,
			emailCodePrefix + "ip:" + o.ip, emailCodePrefix + "ip_targets:" + o.ip,
			emailCodePrefix + "user:" + o.user, emailCodePrefix + "user_targets:" + o.user, emailCodePrefix + "block:" + o.user,
			emailCodePrefix + "shared", emailCodePrefix + "reserve:" + o.pool(),
			emailCodePrefix + "stats:" + time.Now().UTC().Format("20060102"),
		}
		limited, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		reason, err := emailCodeLimitScript.Run(limited, l.client, keys,
			uuid.NewString(), o.mailbox, o.user != "", o.purpose,
			p.WindowMinutes*60000, p.IPMax, p.UserMax, p.EmailMax, p.IPDistinctMax, p.UserDistinctMax,
			p.CooldownSeconds*1000, p.UserBlockMinutes*60000, p.SharedPerMinute, p.ReservePerMinute).Text()
		if err == nil {
			return reason, false
		}
	}
	if ctx.Err() != nil {
		return "canceled", true
	}
	return l.emergencyReserve(time.Now(), p, o), true
}

type emergencyAdmission struct {
	emailCodeOrigin
	at       time.Time
	reserved bool
}

// A script outage must not introduce another hard Redis dependency. Use a
// stricter, per-process emergency budget. Store only admitted hashes/IDs, at
// most (5 shared + 5 reserved) * 60, even with unbounded source rotation.
func (l *emailCodeLimiter) emergencyReserve(now time.Time, p EmailCodeProtection, o emailCodeOrigin) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	keep := time.Duration(max(p.WindowMinutes*60, p.CooldownSeconds)) * time.Second
	shared, reserved := 0, false
	for len(l.emergency) > 0 && now.Sub(l.emergency[0].at) >= keep {
		l.emergency = l.emergency[1:]
	}
	for _, v := range l.emergency {
		if v.mailbox == o.mailbox || v.ip == o.ip || (o.user != "" && v.user == o.user) {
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
