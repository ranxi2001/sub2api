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
