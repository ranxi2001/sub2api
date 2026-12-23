package emailguard

import (
	"context"
	"errors"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestEmailCodeRollingCapacity(t *testing.T) {
	server := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: server.Addr()})
	defer func() { _ = client.Close() }()
	l := New(client)
	p := DefaultPolicy()
	p.SharedPerMinute, p.ReservePerMinute = 1, 1
	now := time.Now().UTC().Truncate(time.Minute).Add(59 * time.Second)
	server.SetTime(now)
	request := func(key, flow, expected string) {
		t.Helper()
		d := l.ReserveEmailCode(context.Background(), p, Origin{IP: key, Mailbox: key, Session: "pending", Purpose: flow})
		require.False(t, d.Degraded)
		require.Equal(t, expected, d.Reason)
	}
	request("a", Registration, "allowed")
	server.SetTime(now.Add(2 * time.Second))
	request("b", OAuth, "reserved")
	request("c", Registration, "site_burst")
	request("d", "recovery", "reserved")
	server.SetTime(now.Add(time.Minute))
	request("c", Registration, "allowed")
	request("e", Registration, "site_burst")
	server.SetTime(now.Add(62 * time.Second))
	request("e", Registration, "reserved")
}

type noScripts struct{}

func (noScripts) DialHook(next redis.DialHook) redis.DialHook { return next }
func (noScripts) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}
func (noScripts) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		if cmd.Name() == "eval" || cmd.Name() == "evalsha" {
			return errors.New("script unavailable")
		}
		return next(ctx, cmd)
	}
}

func guardNode(t *testing.T, s *miniredis.Miniredis, degraded bool) *Limiter {
	t.Helper()
	c := redis.NewClient(&redis.Options{Addr: s.Addr(), MaxRetries: -1})
	if degraded {
		c.AddHook(noScripts{})
	}
	t.Cleanup(func() { _ = c.Close() })
	return New(c)
}

func TestEmailCodeDegradationSharesHistory(t *testing.T) {
	s := miniredis.RunT(t)
	a, b, c := guardNode(t, s, false), guardNode(t, s, true), guardNode(t, s, true)
	p := DefaultPolicy()
	ctx := context.Background()
	o := Origin{IP: "a", Mailbox: "one", Purpose: Registration}
	require.Equal(t, "allowed", a.ReserveEmailCode(ctx, p, o).Reason)
	require.Equal(t, "cooldown", b.ReserveEmailCode(ctx, p, o).Reason)
	o.Mailbox = "two"
	require.Equal(t, "emergency_rate", b.ReserveEmailCode(ctx, p, o).Reason)
	o.IP = "b"
	d := b.ReserveEmailCode(ctx, p, o)
	require.True(t, d.Degraded)
	require.Equal(t, "allowed", d.Reason)
	require.Equal(t, "cooldown", c.ReserveEmailCode(ctx, p, o).Reason)
	require.Equal(t, "cooldown", a.ReserveEmailCode(ctx, p, o).Reason)
	o.User = "actor"
	o.IP, o.Mailbox = "c", "three"
	require.NoError(t, s.Set(o.keys()[6], "1"))
	require.Equal(t, "emergency_rate", b.ReserveEmailCode(ctx, p, o).Reason)
	require.Equal(t, "unavailable", New(nil).ReserveEmailCode(ctx, p, o).Reason)
}

func TestEmailCodeEmergencyConcurrency(t *testing.T) {
	s := miniredis.RunT(t)
	nodes := []*Limiter{guardNode(t, s, true), guardNode(t, s, true)}
	p := DefaultPolicy()
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			key := strconv.Itoa(i)
			d := nodes[i%2].ReserveEmailCode(context.Background(), p, Origin{IP: key, Mailbox: key, Purpose: Registration})
			if !d.Degraded {
				t.Error("expected degraded decision")
			}
			if d.Reason == "allowed" || d.Reason == "reserved" {
				admitted.Add(1)
			}
		}()
	}
	wg.Wait()
	require.Positive(t, admitted.Load())
	require.LessOrEqual(t, admitted.Load(), int32(6))
	require.Equal(t, int64(admitted.Load()), nodes[0].client.ZCard(context.Background(), emailCodePrefix+"shared").Val()+nodes[0].client.ZCard(context.Background(), emailCodePrefix+"reserve:registration").Val())
}

func TestEmailCodePendingLease(t *testing.T) {
	s := miniredis.RunT(t)
	a, b := guardNode(t, s, false), guardNode(t, s, true)
	p := DefaultPolicy()
	ctx := context.Background()
	o := Origin{IP: "a", Mailbox: "one", Purpose: Registration, Queued: true}
	first := a.ReserveEmailCode(ctx, p, o)
	require.NotNil(t, first.Pending)
	s.FastForward(70 * time.Second)
	require.Equal(t, "cooldown", b.ReserveEmailCode(ctx, p, o).Reason)
	require.NoError(t, first.Pending.Claim(ctx))
	require.Error(t, first.Pending.Claim(ctx))
	require.Equal(t, "cooldown", a.ReserveEmailCode(ctx, p, o).Reason)
	s.FastForward(time.Minute)
	second := a.ReserveEmailCode(ctx, p, o)
	require.NotNil(t, second.Pending)
	s.FastForward(queueHold)
	third := a.ReserveEmailCode(ctx, p, o)
	require.NotNil(t, third.Pending)
	require.Error(t, second.Pending.Claim(ctx))
	require.NoError(t, third.Pending.Claim(ctx))
}
