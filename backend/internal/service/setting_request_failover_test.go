package service

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

type failoverSettingRepoStub struct {
	SettingRepository
	value string
	err   error
	reads int
}

func (r *failoverSettingRepoStub) GetValue(context.Context, string) (string, error) {
	r.reads++
	if r.err != nil {
		return "", r.err
	}
	return r.value, nil
}

func (r *failoverSettingRepoStub) Set(_ context.Context, _, value string) error {
	r.value = value
	return nil
}

func TestRequestFailoverSettingsHotPath(t *testing.T) {
	defaults := DefaultRequestFailoverSettings()
	require.False(t, defaults.Enabled)
	custom := RequestFailoverSettings{Enabled: true, FirstOutputSeconds: 60, HighEffortFirstOutputSeconds: 90, MaxTimeoutSwitches: 1}

	require.False(t, (*SettingService)(nil).requestFailoverSettings(t.Context()).Enabled)
	for _, broken := range []string{"", "{", `{}`, `{"enabled":true,"first_output_seconds":1}`, `{"first_output_seconds":600}`} {
		s := &SettingService{settingRepo: &failoverSettingRepoStub{value: broken}}
		require.Equal(t, defaults, s.requestFailoverSettings(t.Context()), broken)
	}

	synctest.Test(t, func(t *testing.T) {
		repo := &failoverSettingRepoStub{err: errors.New("database is down")}
		s := &SettingService{settingRepo: repo}
		require.Equal(t, defaults, s.requestFailoverSettings(t.Context()))

		repo.err = nil
		require.NoError(t, s.SetRequestFailoverSettings(t.Context(), custom))
		reads := repo.reads
		require.Equal(t, custom, s.requestFailoverSettings(t.Context()), "a save takes effect at once")
		require.Equal(t, reads, repo.reads, "and needs no database read")

		time.Sleep(requestFailoverCacheTTL + time.Second)
		repo.err = errors.New("database is down")
		require.Equal(t, custom, s.requestFailoverSettings(t.Context()), "an outage keeps the last value")

		time.Sleep(requestFailoverErrorTTL + time.Second)
		repo.err, repo.value = nil, `{"enabled":false}`
		require.False(t, s.requestFailoverSettings(t.Context()).Enabled, "another node's change arrives")
	})
}
