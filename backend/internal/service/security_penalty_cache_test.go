package service

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

type securityPenaltyConfigSettings struct {
	SettingRepository
	read func(context.Context) (map[string]string, error)
}

func (r *securityPenaltyConfigSettings) GetMultiple(ctx context.Context, _ []string) (map[string]string, error) {
	return r.read(ctx)
}

func securityPenaltyConfigValues(t *testing.T, cfg SecurityPenaltyConfig) map[string]string {
	t.Helper()
	raw, err := json.Marshal(cfg)
	require.NoError(t, err)
	return map[string]string{
		SettingKeySecurityPenalty:          string(raw),
		SettingKeyRiskControlEnabled:       "true",
		SettingKeyCyberPolicyUserAllowlist: "8",
	}
}

func expectSecurityPenaltySave(t *testing.T, mock sqlmock.Sqlmock, old, next SecurityPenaltyConfig, commitErr error) {
	t.Helper()
	oldJSON, err := json.Marshal(old)
	require.NoError(t, err)
	next.RiskControlEnabled = false
	nextJSON, err := json.Marshal(next)
	require.NoError(t, err)
	mock.ExpectBegin()
	mock.ExpectQuery("SELECT value FROM settings WHERE key=\\$1 FOR UPDATE").
		WithArgs(SettingKeySecurityPenalty).
		WillReturnRows(sqlmock.NewRows([]string{"value"}).AddRow(string(oldJSON)))
	mock.ExpectExec("UPDATE settings SET value=\\$2,updated_at=NOW\\(\\) WHERE key=\\$1").
		WithArgs(SettingKeySecurityPenalty, string(nextJSON)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	commit := mock.ExpectCommit()
	if commitErr != nil {
		commit.WillReturnError(commitErr)
	}
}

type securityPenaltyConfigResult struct {
	cfg SecurityPenaltyConfig
	err error
}

func awaitSecurityPenaltyConfig(t *testing.T, ctx context.Context, result <-chan securityPenaltyConfigResult) SecurityPenaltyConfig {
	t.Helper()
	select {
	case got := <-result:
		require.NoError(t, got.err)
		return got.cfg
	case <-ctx.Done():
		t.Fatal("configuration operation did not finish: ", ctx.Err())
		return SecurityPenaltyConfig{}
	}
}

func TestSecurityPenaltyConfigSaveSupersedesInFlightReads(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	v1 := penaltyTestConfig()
	v2 := v1
	v2.Version++
	v2.Enabled = false
	v3 := v2
	v3.Version++
	v3.Enabled = true
	v3.Policy = "user_block"
	v3.AllGroups = false
	v3.GroupIDs = []int64{42}
	v3.ExemptUserIDs = []int64{7}
	values1, values2, values3 := securityPenaltyConfigValues(t, v1), securityPenaltyConfigValues(t, v2), securityPenaltyConfigValues(t, v3)
	started1, started2 := make(chan struct{}), make(chan struct{})
	release1, release2 := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	repo := &securityPenaltyConfigSettings{read: func(ctx context.Context) (map[string]string, error) {
		// Capture the repository snapshot before waiting; releasing the old
		// request must not silently replace its data with the current settings.
		values := values3
		var started, release chan struct{}
		switch calls.Add(1) {
		case 1:
			values, started, release = values1, started1, release1
		case 2:
			values, started, release = values2, started2, release2
		}
		if started != nil {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return values, nil
	}}
	s := NewSecurityPenaltyService(db, repo, nil)
	oldRead := make(chan securityPenaltyConfigResult, 1)
	go func() {
		cfg, err := s.GetConfig(ctx)
		oldRead <- securityPenaltyConfigResult{cfg, err}
	}()
	select {
	case <-started1:
	case <-ctx.Done():
		t.Fatal("old settings read did not start: ", ctx.Err())
	}
	expectSecurityPenaltySave(t, mock, v1, v2, nil)
	firstSave := make(chan securityPenaltyConfigResult, 1)
	go func() {
		input := v2
		input.Version = v1.Version
		cfg, err := s.SaveConfig(ctx, input)
		firstSave <- securityPenaltyConfigResult{cfg, err}
	}()
	select {
	case <-started2:
		// Save has committed V2 and begun a fresh read without joining V1.
	case <-ctx.Done():
		t.Fatal("save joined the obsolete settings read: ", ctx.Err())
	}
	expectSecurityPenaltySave(t, mock, v2, v3, nil)
	secondSave := make(chan securityPenaltyConfigResult, 1)
	go func() {
		input := v3
		input.Version = v2.Version
		cfg, err := s.SaveConfig(ctx, input)
		secondSave <- securityPenaltyConfigResult{cfg, err}
	}()
	want := v3
	want.trustedUserIDs = []int64{8}
	require.Equal(t, want, awaitSecurityPenaltyConfig(t, ctx, secondSave), "latest save must finish while both older reads remain blocked")
	got, err := s.GetConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, want, got)
	admission, err := s.Admission(ctx, 7, "session")
	require.NoError(t, err)
	require.Equal(t, SecurityPenaltyAdmission{}, admission, "the newly exempt user must not query punishment state")
	close(release1)
	require.Equal(t, want, awaitSecurityPenaltyConfig(t, ctx, oldRead), "old reader must retry instead of publishing V1")
	close(release2)
	require.Equal(t, want, awaitSecurityPenaltyConfig(t, ctx, firstSave), "superseded save refresh must return current settings, not V2")
	got, err = s.GetConfig(ctx)
	require.NoError(t, err)
	require.Equal(t, want, got, "late readers must not overwrite the current cache")
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestSecurityPenaltyConfigCacheCopiesAndExpiry(t *testing.T) {
	v1 := penaltyTestConfig()
	v1.AllGroups = false
	v1.GroupIDs = []int64{10}
	v1.ExemptUserIDs = []int64{7}
	target := int64(20)
	v1.TargetGroupID = &target
	v2 := v1
	v2.Version++
	v2.ObserveOnly = true
	values1, values2 := securityPenaltyConfigValues(t, v1), securityPenaltyConfigValues(t, v2)
	var calls atomic.Int32
	s := NewSecurityPenaltyService(nil, &securityPenaltyConfigSettings{read: func(context.Context) (map[string]string, error) {
		if calls.Add(1) == 1 {
			return values1, nil
		}
		return values2, nil
	}}, nil)
	before := time.Now()
	first, err := s.GetConfig(t.Context())
	require.NoError(t, err)
	entry := s.cachedPtr.Load()
	require.NotNil(t, entry)
	require.False(t, entry.expires.Before(before.Add(penaltyConfigTTL)))
	require.False(t, entry.expires.After(time.Now().Add(penaltyConfigTTL)))
	// Keep scheduler pauses out of the independent copy-isolation assertions.
	s.cachedPtr.Store(&securityPenaltyCacheEntry{cfg: entry.cfg, expires: time.Now().Add(time.Hour)})
	want := v1
	want.trustedUserIDs = []int64{8}
	require.Equal(t, want, first)
	first.GroupIDs[0], first.ExemptUserIDs[0], first.trustedUserIDs[0], *first.TargetGroupID = 99, 99, 99, 99
	second, err := s.GetConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, second, "refresh result must not share mutable fields with the cached snapshot")
	// Mutate a cache-hit result while other callers read the snapshot. This is
	// also exercised by the parent's remote race check; no shared data is intended.
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := int64(0); i < 100; i++ {
			second.GroupIDs[0], second.ExemptUserIDs[0], second.trustedUserIDs[0], *second.TargetGroupID = i, i, i, i
		}
	}()
	defer wg.Wait()
	for i := 0; i < 100; i++ {
		got, err := s.GetConfig(t.Context())
		require.NoError(t, err)
		require.Equal(t, want, got, "cache hits must return independent mutable fields")
	}
	wg.Wait()
	require.EqualValues(t, 1, calls.Load(), "fresh cache hits must not query settings")
	// Expire the snapshot explicitly instead of depending on a wall-clock sleep.
	s.cachedPtr.Store(&securityPenaltyCacheEntry{cfg: entry.cfg, expires: time.Now().Add(-time.Second)})
	want.Version++
	want.ObserveOnly = true
	got, err := s.GetConfig(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, got)
	require.EqualValues(t, 2, calls.Load())
}

func TestSecurityPenaltyConfigRefreshFailuresAreNotCached(t *testing.T) {
	repoErr := errors.New("settings unavailable")
	valid := securityPenaltyConfigValues(t, penaltyTestConfig())
	for _, tc := range []struct {
		name   string
		values map[string]string
		err    error
	}{
		{name: "repository", err: repoErr},
		{name: "invalid JSON", values: map[string]string{SettingKeySecurityPenalty: "{"}},
		{name: "invalid config", values: map[string]string{SettingKeySecurityPenalty: `{"policy":"unsupported"}`}},
		{name: "invalid allowlist", values: map[string]string{SettingKeyCyberPolicyUserAllowlist: "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			s := NewSecurityPenaltyService(nil, &securityPenaltyConfigSettings{read: func(context.Context) (map[string]string, error) {
				calls++
				if calls == 1 {
					return tc.values, tc.err
				}
				return valid, nil
			}}, nil)
			expired := &securityPenaltyCacheEntry{cfg: penaltyTestConfig(), expires: time.Now().Add(-time.Second)}
			if tc.err != nil {
				expired.expires = time.Now().Add(-penaltyConfigMaxStale)
			}
			s.cachedPtr.Store(expired)
			got, err := s.GetConfig(t.Context())
			require.Error(t, err)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
			}
			require.Equal(t, SecurityPenaltyConfig{}, got, "do not serve an expired snapshot on failure")
			require.Same(t, expired, s.cachedPtr.Load(), "failed reads must not publish a snapshot")
			got, err = s.GetConfig(t.Context())
			require.NoError(t, err)
			require.True(t, got.Applies(7))
			require.Equal(t, 2, calls, "the next request must retry the repository")
		})
	}
}

func TestSecurityPenaltyConfigSaveFailureSemantics(t *testing.T) {
	for _, commitFails := range []bool{true, false} {
		name := "refresh fails after commit"
		if commitFails {
			name = "commit fails"
		}
		t.Run(name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			t.Cleanup(func() { _ = db.Close() })
			v1 := penaltyTestConfig()
			v2 := v1
			v2.Version++
			v2.Enabled = false
			values := securityPenaltyConfigValues(t, v2)
			failure := errors.New("synthetic save failure")
			var commitErr error
			if commitFails {
				commitErr = failure
			}
			expectSecurityPenaltySave(t, mock, v1, v2, commitErr)
			reads := 0
			s := NewSecurityPenaltyService(db, &securityPenaltyConfigSettings{read: func(context.Context) (map[string]string, error) {
				reads++
				if reads == 1 {
					return nil, failure
				}
				return values, nil
			}}, nil)
			entry := &securityPenaltyCacheEntry{cfg: v1, expires: time.Now().Add(time.Hour)}
			s.cachedPtr.Store(entry)
			input := v2
			input.Version = v1.Version
			got, err := s.SaveConfig(t.Context(), input)
			require.ErrorIs(t, err, failure)
			require.Equal(t, SecurityPenaltyConfig{}, got)
			if commitFails {
				require.Same(t, entry, s.cachedPtr.Load(), "a failed commit must not invalidate the valid cache")
				require.Zero(t, reads)
				got, err = s.GetConfig(t.Context())
				require.NoError(t, err)
				require.Equal(t, v1, got)
			} else {
				require.Nil(t, s.cachedPtr.Load(), "a committed save must invalidate the old cache even if refresh fails")
				got, err = s.GetConfig(t.Context())
				require.NoError(t, err)
				require.Equal(t, v2.Version, got.Version)
				require.False(t, got.Enabled)
				require.True(t, got.RiskControlEnabled, "postcommit refresh must retain current master settings")
				require.Equal(t, []int64{8}, got.trustedUserIDs)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

func TestSecurityPenaltyConfigPreservesEmptyScopeJSON(t *testing.T) {
	s := NewSecurityPenaltyService(nil, &securityPenaltyConfigSettings{read: func(context.Context) (map[string]string, error) {
		return map[string]string{}, nil
	}}, nil)
	for i := 0; i < 2; i++ {
		cfg, err := s.GetConfig(t.Context())
		require.NoError(t, err)
		raw, err := json.Marshal(cfg)
		require.NoError(t, err)
		require.Contains(t, string(raw), `"group_ids":[]`)
		require.Contains(t, string(raw), `"exempt_user_ids":[]`)
	}
}

func TestSecurityPenaltyConfigStaleOnReadError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := t.Context()
		failure := errors.New("storage offline")
		var values map[string]string
		calls := 0
		s := NewSecurityPenaltyService(nil, &securityPenaltyConfigSettings{read: func(context.Context) (map[string]string, error) {
			calls++
			if values == nil {
				return nil, failure
			}
			return values, nil
		}}, nil)
		_, err := s.GetConfig(ctx)
		require.ErrorIs(t, err, failure, "cold start")
		cfg := penaltyTestConfig()
		values = securityPenaltyConfigValues(t, cfg)
		fresh, err := s.GetConfig(ctx)
		require.NoError(t, err)
		values = nil
		time.Sleep(penaltyConfigTTL)
		stale, err := s.GetConfig(ctx)
		require.NoError(t, err)
		require.Equal(t, fresh, stale)
		require.True(t, stale.Applies(7))
		require.False(t, stale.Applies(8))
		stale.trustedUserIDs[0] = 7
		again, err := s.GetConfig(ctx)
		require.NoError(t, err)
		require.Equal(t, fresh, again)
		require.Equal(t, 3, calls)
		time.Sleep(penaltyConfigMaxStale - time.Millisecond)
		_, err = s.GetConfig(ctx)
		require.NoError(t, err)
		require.EqualValues(t, 2, s.staleRefreshes.Load())
		time.Sleep(time.Millisecond)
		_, err = s.GetConfig(ctx)
		require.ErrorIs(t, err, failure, "retry window must not extend stale lifetime")
		cfg.Enabled = false
		cfg.Version++
		values = securityPenaltyConfigValues(t, cfg)
		recovered, err := s.GetConfig(ctx)
		require.NoError(t, err)
		require.Equal(t, cfg.Version, recovered.Version)
		require.False(t, recovered.Applies(7))
	})
}
