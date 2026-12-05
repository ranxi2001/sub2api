//go:build unit

package service

import (
	"context"
	"errors"
	"github.com/stretchr/testify/require"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestGroupQualityPolicyDefaultsToLegacy(t *testing.T) {
	for _, tc := range []struct {
		value string
		err   error
		want  bool
	}{{"", ErrSettingNotFound, false}, {"", errors.New("offline"), false}, {"true", nil, true}, {"false", nil, false}, {"invalid", nil, false}} {
		svc := NewSettingService(&multiGroupSettingRepo{value: tc.value, err: tc.err}, nil)
		require.Equal(t, tc.want, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	}
}

type countedQualityPolicyRepo struct {
	SettingRepository
	calls   atomic.Int32
	value   string
	fail    bool
	entered chan struct{}
	release chan struct{}
}

func (r *countedQualityPolicyRepo) GetValue(ctx context.Context, _ string) (string, error) {
	r.calls.Add(1)
	if r.entered != nil {
		close(r.entered)
		select {
		case <-r.release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	if r.fail {
		return "", errors.New("offline")
	}
	return r.value, nil
}
func TestGroupQualityDefaultOffCachesReadsAndCoalescesConcurrentRefresh(t *testing.T) {
	repo := &countedQualityPolicyRepo{entered: make(chan struct{}), release: make(chan struct{})}
	svc := NewSettingService(repo, nil)
	done := make(chan bool, 1)
	go func() { done <- svc.APIKeyGroupQualityRoutingEnabled(context.Background()) }()
	<-repo.entered
	var wg sync.WaitGroup
	for range 128 {
		wg.Add(1)
		go func() { defer wg.Done(); require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background())) }()
	}
	wg.Wait()
	close(repo.release)
	require.False(t, <-done)
	for range 10000 {
		require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	}
	require.EqualValues(t, 1, repo.calls.Load(), "default-off traffic performs one bounded read, no per-request query")
}
func TestGroupQualityPolicyPropagationAndFailureUsesLegacy(t *testing.T) {
	repo := &countedQualityPolicyRepo{value: "false"}
	svc := NewSettingService(repo, nil)
	require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	repo.value = "true"
	require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()), "save may wait up to TTL")
	svc.groupQualityPolicyCache.current.Store(&cachedGroupQualityPolicy{expires: time.Now().Add(-time.Second)})
	require.True(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	repo.fail = true
	svc.groupQualityPolicyCache.current.Store(&cachedGroupQualityPolicy{enabled: true, expires: time.Now().Add(-time.Second)})
	require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()), "stale enabled must not survive DB failure")
	for range 1000 {
		require.False(t, svc.APIKeyGroupQualityRoutingEnabled(context.Background()))
	}
	require.EqualValues(t, 3, repo.calls.Load())
}
