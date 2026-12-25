//go:build unit

package service

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type failoverPolicyRepo struct {
	SettingRepository
	calls   atomic.Int32
	value   string
	err     error
	entered chan struct{}
	release chan struct{}
	keys    []string
}

func (r *failoverPolicyRepo) GetValue(ctx context.Context, key string) (string, error) {
	r.calls.Add(1)
	r.keys = append(r.keys, key)
	if r.entered != nil {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	return r.value, r.err
}

func TestGroupFailoverPolicyDefaultOff(t *testing.T) {
	var absent *SettingService
	require.False(t, absent.APIKeyGroupFailoverEnabled(context.Background()))
	require.False(t, (&SettingService{}).APIKeyGroupFailoverEnabled(context.Background()))
	for _, tc := range []struct {
		name, value string
		err         error
		want        bool
	}{
		{"missing", "", ErrSettingNotFound, false},
		{"offline", "true", errors.New("offline"), false},
		{"enabled", "true", nil, true},
		{"disabled", "false", nil, false},
		{"invalid", "TRUE", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := &failoverPolicyRepo{value: tc.value, err: tc.err}
			svc := NewSettingService(repo, nil)
			require.Equal(t, tc.want, svc.APIKeyGroupFailoverEnabled(context.Background()))
			require.Equal(t, []string{SettingKeyAPIKeyGroupFailoverEnabled}, repo.keys)
		})
	}
}

func TestGroupFailoverPolicyCoalescesAndCachesDefaultOff(t *testing.T) {
	repo := &failoverPolicyRepo{entered: make(chan struct{}), release: make(chan struct{})}
	svc := NewSettingService(repo, nil)
	done := make(chan bool, 1)
	go func() { done <- svc.APIKeyGroupFailoverEnabled(context.Background()) }()
	<-repo.entered
	var wg sync.WaitGroup
	var enabled atomic.Int32
	for range 128 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if svc.APIKeyGroupFailoverEnabled(context.Background()) {
				enabled.Add(1)
			}
		}()
	}
	wg.Wait()
	close(repo.release)
	require.False(t, <-done)
	require.Zero(t, enabled.Load())
	for range 1000 {
		require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()))
	}
	require.EqualValues(t, 1, repo.calls.Load())
}

func TestGroupFailoverPolicyPropagationAndIndependentCache(t *testing.T) {
	repo := &failoverPolicyRepo{value: "false"}
	svc := NewSettingService(repo, nil)
	svc.groupQualityPolicyCache.current.Store(&cachedGroupQualityPolicy{enabled: true, expires: time.Now().Add(time.Hour)})
	require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()))
	repo.value = "true"
	require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()), "saved value waits at most the cache TTL")
	svc.groupFailoverPolicyCache.current.Store(&cachedGroupFailoverPolicy{expires: time.Now().Add(-time.Second)})
	require.True(t, svc.APIKeyGroupFailoverEnabled(context.Background()))
	repo.err = errors.New("offline")
	svc.groupFailoverPolicyCache.current.Store(&cachedGroupFailoverPolicy{enabled: true, expires: time.Now().Add(-time.Second)})
	require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()), "stale enabled must not survive a failed refresh")
	require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()))
	require.True(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()), "quality policy cache is independent")
	require.EqualValues(t, 3, repo.calls.Load())
}

func TestGroupFailoverPolicyReadIsBounded(t *testing.T) {
	repo := &failoverPolicyRepo{entered: make(chan struct{}), release: make(chan struct{})}
	svc := NewSettingService(repo, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	require.False(t, svc.APIKeyGroupFailoverEnabled(ctx))
	require.Less(t, time.Since(start), time.Second)
	require.False(t, svc.APIKeyGroupFailoverEnabled(context.Background()))
	require.EqualValues(t, 1, repo.calls.Load())
}
