package service

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIWebSocketIngressSettingsRoundTripAndLegacy(t *testing.T) {
	repo := &panelRateLimitSettingRepo{values: map[string]string{}}
	svc := NewSettingService(repo, nil)
	mode, err := svc.GetOpenAIWebSocketIngressMode(context.Background())
	require.NoError(t, err)
	require.Equal(t, OpenAIWebSocketIngressModeAuto, mode)
	require.Equal(t, OpenAIWebSocketIngressModeAuto, svc.ResolveOpenAIWebSocketIngressMode(context.Background()))
	for _, want := range []string{OpenAIWebSocketIngressModeEnabled, OpenAIWebSocketIngressModeDisabled, OpenAIWebSocketIngressModeAuto} {
		require.NoError(t, svc.SetOpenAIWebSocketIngressMode(context.Background(), want))
		got, getErr := svc.GetOpenAIWebSocketIngressMode(context.Background())
		require.NoError(t, getErr)
		require.Equal(t, want, got)
		require.Equal(t, want, svc.ResolveOpenAIWebSocketIngressMode(context.Background()))
	}
	repo.values = map[string]string{SettingKeyOpenAIWebSocketIngressEnabled: "false"}
	svc = NewSettingService(repo, nil)
	mode, err = svc.GetOpenAIWebSocketIngressMode(context.Background())
	require.NoError(t, err)
	require.Equal(t, OpenAIWebSocketIngressModeDisabled, mode)
	repo.values[SettingKeyOpenAIWebSocketIngressEnabled] = "true"
	svc = NewSettingService(repo, nil)
	mode, err = svc.GetOpenAIWebSocketIngressMode(context.Background())
	require.NoError(t, err)
	require.Equal(t, OpenAIWebSocketIngressModeEnabled, mode)
	require.Error(t, svc.SetOpenAIWebSocketIngressMode(context.Background(), "broken"))
}

func TestOpenAIWebSocketIngressSettingsConcurrentResolveKeepsSavedValue(t *testing.T) {
	repo := &panelRateLimitSettingRepo{values: map[string]string{}}
	svc := NewSettingService(repo, nil)
	require.NoError(t, svc.SetOpenAIWebSocketIngressMode(context.Background(), OpenAIWebSocketIngressModeEnabled))
	var group sync.WaitGroup
	for i := 0; i < 20; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			_ = svc.ResolveOpenAIWebSocketIngressMode(context.Background())
		}()
	}
	group.Wait()
	require.Equal(t, OpenAIWebSocketIngressModeEnabled, svc.ResolveOpenAIWebSocketIngressMode(context.Background()))
	repo.getValueErr = errors.New("database unavailable")
	require.Equal(t, OpenAIWebSocketIngressModeEnabled, svc.ResolveOpenAIWebSocketIngressMode(context.Background()))
}
