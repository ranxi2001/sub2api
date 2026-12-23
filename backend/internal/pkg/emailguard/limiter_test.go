package emailguard

import (
	"context"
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
		reason, local := l.ReserveEmailCode(context.Background(), p, Origin{IP: key, Mailbox: key, Purpose: flow})
		require.False(t, local)
		require.Equal(t, expected, reason)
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

func TestEmailCodeEmergencyConcurrency(t *testing.T) {
	l := New(nil)
	p := DefaultPolicy()
	var admitted atomic.Int32
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			origin := Origin{IP: strconv.Itoa(i), Mailbox: strconv.Itoa(i), Purpose: Registration}
			reason, local := l.ReserveEmailCode(context.Background(), p, origin)
			if !local {
				t.Error("expected per-instance emergency budget")
			}
			switch reason {
			case "allowed", "reserved":
				admitted.Add(1)
			case "site_burst":
			default:
				t.Errorf("unexpected decision %s", reason)
			}
		}()
	}
	wg.Wait()
	require.EqualValues(t, 6, admitted.Load())
}
